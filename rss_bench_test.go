package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type rssBenchmarkCase struct {
	name                           string
	feeds, items, prefixed, legacy int
	history                        int
	rssDelay, telegramDelay        time.Duration
}

var rssBenchmarkCases = []rssBenchmarkCase{
	{name: "Small", feeds: 2, items: 20, prefixed: 8, legacy: 2, rssDelay: 250 * time.Microsecond, telegramDelay: 100 * time.Microsecond},
	{name: "Many", feeds: 2, items: 400, prefixed: 70, legacy: 10, rssDelay: 250 * time.Microsecond},
	{name: "Dense", feeds: 1, items: 160, prefixed: 16, legacy: 8, history: 512},
}

type rssBenchmarkNotice struct {
	key, link, keyword string
	fail               bool
}

type rssBenchmarkFeed struct {
	items    []Item
	keywords []string
}

type rssBenchmarkFixture struct {
	config   Config
	feeds    []rssBenchmarkFeed
	bodies   map[string][]byte
	xmlBytes int
	seed     map[string]time.Time
	want     map[string]time.Time
	notices  []rssBenchmarkNotice
}

func (c rssBenchmarkCase) fixture(b *testing.B) rssBenchmarkFixture {
	b.Helper()
	f := rssBenchmarkFixture{
		bodies: make(map[string][]byte),
		seed:   make(map[string]time.Time),
		want:   make(map[string]time.Time),
	}
	switch c.name {
	case "Small":
		f.config.Keywords = KeywordList{
			{Text: "德鸡"}, {Text: "绿云"}, {Text: "V.PS"}, {Text: "搬瓦工"},
			{Text: "Claude", Source: "ns"}, {Text: "Codex", Source: "ld"},
		}
	case "Many":
		for i := range 2048 {
			keyword := Keyword{Text: fmt.Sprintf("Plan-%04d", i)}
			if i%5 == 0 {
				keyword.Text += " Tokyo"
			}
			switch {
			case i >= 1536:
				keyword.Source = "ld"
			case i >= 1024:
				keyword.Source = "ns"
			}
			f.config.Keywords = append(f.config.Keywords, keyword)
		}
	case "Dense":
		for i := range 16 {
			f.config.Keywords = append(f.config.Keywords, Keyword{Text: fmt.Sprintf("Batch-%02d", i)})
		}
	}

	seedTime := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	for i := range c.history {
		key := fmt.Sprintf("archive:%04d", i)
		f.seed[key], f.want[key] = seedTime, seedTime
	}
	f.config.Telegram.Token = "fixture"
	f.config.Telegram.ChatIDs = []int64{42}
	f.config.CacheFile = "sent_cache.json"
	hosts := []string{"ns", "ld"}

	for feedIndex := range c.feeds {
		id := hosts[feedIndex]
		feed := RSSFeed{ID: id, Name: id, URL: "http://" + id + ".invalid/rss"}
		f.config.RSS.Feeds = append(f.config.RSS.Feeds, feed)
		var group rssBenchmarkFeed
		for _, keyword := range f.config.Keywords {
			if keyword.Source == "" || keyword.Source == id {
				group.keywords = append(group.keywords, keyword.Text)
			}
		}
		for i := range c.items {
			guid := fmt.Sprintf("%s-%04d", id, i)
			key := id + ":" + guid
			item := Item{
				GUID: guid, Link: "https://posts.invalid/" + guid,
				Title:       fmt.Sprintf("VPS offer and transfer discussion #%04d", i),
				Description: "Looking for a low-cost VPS. Specs, transfer price, renewal, and provider reviews. 想了解线路、流量和续费价格。",
				Creator:     "fixture", Category: "trade", PubDate: "Wed, 01 Jan 2025 00:00:00 GMT",
			}
			var keyword string
			var fail bool
			switch c.name {
			case "Small":
				switch i {
				case 10:
					keyword = "V.PS"
				case 11:
					keyword = f.config.Keywords[4+feedIndex].Text
				}
			case "Many":
				item.Description = strings.Repeat(item.Description+" ", 8)
				switch i {
				case 80, 240:
					keyword = f.config.Keywords[i-80].Text
				case 160, 320:
					keyword = f.config.Keywords[1024+feedIndex*512+i-160].Text
				case 81:
					// A keyword scoped to the other feed must not trigger a notice.
					item.Title += " " + f.config.Keywords[1024+(1-feedIndex)*512].Text
				}
			case "Dense":
				if i >= 24 && i < 120 {
					keyword = f.config.Keywords[i%16].Text
					fail = i%32 == 24
				}
			}
			if keyword != "" {
				// Put phrase terms in separate fields and vary input casing.
				first, rest, _ := strings.Cut(keyword, " ")
				item.Title += " " + strings.ToUpper(first)
				if rest != "" {
					item.Description += " " + strings.ToUpper(rest)
				}
				f.notices = append(f.notices, rssBenchmarkNotice{key, item.Link, keyword, fail})
			}
			switch {
			case i < c.prefixed:
				f.seed[key], f.want[key] = seedTime, seedTime
			case i < c.prefixed+c.legacy:
				f.seed[guid], f.want[key] = seedTime, seedTime
			case !fail:
				f.want[key] = time.Time{}
			}
			group.items = append(group.items, item)
		}
		body, err := xml.Marshal(RSS{Channel: Channel{Title: feed.Name, Items: group.items}})
		if err != nil {
			b.Fatal(err)
		}
		f.bodies[feed.URL] = body
		f.xmlBytes += len(body)
		f.feeds = append(f.feeds, group)
	}
	return f
}

type rssBenchmarkTransport func(*http.Request) (*http.Response, error)

func (roundTrip rssBenchmarkTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return roundTrip(req)
}

func rssBenchmarkResponse(body io.Reader) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body)}
}

func BenchmarkRSSScan(b *testing.B) {
	for _, c := range rssBenchmarkCases {
		b.Run(c.name, func(b *testing.B) {
			f := c.fixture(b)
			oldConfig, oldDir, oldCache := config, execDir, sentCache
			oldRSS, oldTelegram, oldBase := rssClient, telegramCallClient, telegramAPIBase
			oldLog := log.Writer()
			b.Cleanup(func() {
				config, execDir, sentCache = oldConfig, oldDir, oldCache
				rssClient, telegramCallClient, telegramAPIBase = oldRSS, oldTelegram, oldBase
				log.SetOutput(oldLog)
			})
			// Retain log formatting and locking while excluding output-device I/O.
			log.SetOutput(struct{ io.Writer }{io.Discard})
			config, execDir = f.config, b.TempDir()
			cachePath := filepath.Join(execDir, config.CacheFile)
			seedJSON, err := json.MarshalIndent(SentCache{Items: f.seed}, "", "  ")
			if err != nil {
				b.Fatal(err)
			}
			reset := func() {
				sentCache.Items = maps.Clone(f.seed)
				if err := os.WriteFile(cachePath, seedJSON, 0644); err != nil {
					b.Fatal(err)
				}
			}
			readCache := func() SentCache {
				data, err := os.ReadFile(cachePath)
				if err != nil {
					b.Fatal(err)
				}
				var persisted SentCache
				if err := json.Unmarshal(data, &persisted); err != nil {
					b.Fatal(err)
				}
				return persisted
			}

			fetches, notifications := 0, 0
			verify := true
			previousSuccess := ""
			rssClient = &http.Client{Transport: rssBenchmarkTransport(func(req *http.Request) (*http.Response, error) {
				if fetches >= len(config.RSS.Feeds) || req.Method != http.MethodGet ||
					req.URL.String() != config.RSS.Feeds[fetches].URL {
					b.Fatalf("unexpected RSS request #%d: %s %s", fetches, req.Method, req.URL)
				}
				fetches++
				time.Sleep(c.rssDelay)
				return rssBenchmarkResponse(bytes.NewReader(f.bodies[req.URL.String()])), nil
			})}
			telegramAPIBase = "http://telegram.invalid"
			telegramCallClient = &http.Client{Transport: rssBenchmarkTransport(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				if notifications >= len(f.notices) || req.Method != http.MethodPost ||
					req.URL.String() != telegramAPIBase+"/botfixture/sendMessage" {
					b.Fatalf("unexpected notification #%d: %s %s", notifications, req.Method, req.URL)
				}
				notice := f.notices[notifications]
				notifications++
				if verify {
					var payload struct {
						ChatID int64  `json:"chat_id"`
						Text   string `json:"text"`
					}
					if err := json.NewDecoder(req.Body).Decode(&payload); err != nil ||
						payload.ChatID != 42 || !strings.Contains(payload.Text, "href=\""+notice.link+"\"") ||
						!strings.Contains(payload.Text, "匹配关键词:</b> "+notice.keyword+"\n") {
						b.Fatalf("unexpected payload for %s: %+v, %v", notice.key, payload, err)
					}
					if previousSuccess != "" && readCache().Items[previousSuccess].IsZero() {
						b.Fatalf("successful notice %s was not persisted before %s", previousSuccess, notice.key)
					}
					previousSuccess = ""
					if !notice.fail {
						previousSuccess = notice.key
					}
				} else if _, err := io.Copy(io.Discard, req.Body); err != nil {
					b.Fatal(err)
				}
				time.Sleep(c.telegramDelay)
				if notice.fail {
					return rssBenchmarkResponse(strings.NewReader(`{"ok":false,"error_code":429,"description":"fixture failure"}`)), nil
				}
				return rssBenchmarkResponse(strings.NewReader(`{"ok":true,"result":{"message_id":1}}`)), nil
			})}
			scan := func() {
				fetches, notifications = 0, 0
				if err := checkRSS(); err != nil {
					b.Fatal(err)
				}
				if fetches != len(f.feeds) || notifications != len(f.notices) {
					b.Fatalf("got %d fetches and %d notifications, want %d and %d",
						fetches, notifications, len(f.feeds), len(f.notices))
				}
			}
			reset()
			scan()
			persisted := readCache()
			if len(persisted.Items) != len(f.want) || !maps.EqualFunc(persisted.Items, sentCache.Items, time.Time.Equal) {
				b.Fatalf("unexpected persisted cache length or content: got %d entries, want %d", len(persisted.Items), len(f.want))
			}
			for key, wantTime := range f.want {
				got := persisted.Items[key]
				if got.IsZero() || (!wantTime.IsZero() && !got.Equal(wantTime)) {
					b.Fatalf("unexpected persisted time for %s: %v (seed %v)", key, got, wantTime)
				}
			}

			allNotices := f.notices
			f.notices = slices.DeleteFunc(slices.Clone(allNotices), func(n rssBenchmarkNotice) bool { return !n.fail })
			previousSuccess = ""
			scan()
			if !maps.EqualFunc(readCache().Items, persisted.Items, time.Time.Equal) {
				b.Fatal("repeated scan changed the persisted cache")
			}
			f.notices = allNotices

			verify = false
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				reset()
				b.StartTimer()
				scan()
			}
			b.ReportMetric(float64(f.xmlBytes), "xml-bytes")
		})
	}
}

// rssBenchmarkOracle is the matching algorithm in f1eaf04.
func rssBenchmarkOracle(title, description string, keywords []string) []string {
	var matched []string
	titleLower, descriptionLower := strings.ToLower(title), strings.ToLower(description)
	for _, keyword := range keywords {
		parts := strings.Fields(strings.ToLower(keyword))
		if len(parts) == 0 {
			continue
		}
		allMatch := true
		for _, part := range parts {
			if !strings.Contains(titleLower, part) && !strings.Contains(descriptionLower, part) {
				allMatch = false
				break
			}
		}
		if allMatch {
			matched = append(matched, keyword)
		}
	}
	return matched
}

func assertRSSBenchmarkMatch(b *testing.B, m *rssMatcher, title, description string, keywords []string) {
	b.Helper()
	want := rssBenchmarkOracle(title, description, keywords)
	got := m.match(title, description)
	if (got == nil) != (want == nil) || !slices.Equal(got, want) {
		b.Fatalf("match for %q and %q = %q, want %q", title, description, got, want)
	}
}

func BenchmarkRSSMatch(b *testing.B) {
	// These cases cover suffix matches, split words, repeated terms and original
	// strings, Unicode whitespace and lowercasing, and malformed input bytes.
	keywords := []string{"", "\u2003", "SHE", "he", "her", "ers", "hers", "he HERS", "he he",
		"he", "abCD", "he\u2003UP", "Kelvin", "无效", "\xff", "É"}
	for _, count := range []int{0, 128} {
		list := slices.Clone(keywords)
		for i := range count {
			list = append(list, "absent-"+strconv.Itoa(i))
		}
		m := newRSSMatcher(list)
		assertRSSBenchmarkMatch(b, m, "uShErS AB KELVIN 无效 \xff", "cd UP", list)
		assertRSSBenchmarkMatch(b, m, "nothing", "É", list)
		assertRSSBenchmarkMatch(b, m, "", "", list)
		assertRSSBenchmarkMatch(b, m, "ab", "CD", list)
	}
	for _, c := range rssBenchmarkCases {
		b.Run(c.name, func(b *testing.B) {
			f := c.fixture(b)
			matchers := make([]*rssMatcher, len(f.feeds))
			for i, feed := range f.feeds {
				matchers[i] = newRSSMatcher(feed.keywords)
				for _, item := range feed.items {
					assertRSSBenchmarkMatch(b, matchers[i], item.Title, item.Description, feed.keywords)
				}
			}
			total := 0
			for b.Loop() {
				for i, feed := range f.feeds {
					for _, item := range feed.items[c.prefixed+c.legacy:] {
						total += len(matchers[i].match(item.Title, item.Description))
					}
				}
			}
			if total != b.N*len(f.notices) {
				b.Fatalf("got %d matched keywords, want %d", total, b.N*len(f.notices))
			}
		})
	}
}

var rssBenchmarkBuilt *rssMatcher

func BenchmarkRSSBuildMatcher(b *testing.B) {
	for _, c := range rssBenchmarkCases {
		b.Run(c.name, func(b *testing.B) {
			f := c.fixture(b)
			for b.Loop() {
				for _, feed := range f.feeds {
					rssBenchmarkBuilt = newRSSMatcher(feed.keywords)
				}
			}
		})
	}
}
