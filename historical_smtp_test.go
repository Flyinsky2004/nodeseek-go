package main

// Property tests for the email behavior introduced by cad876b ("fix: 邮件模板
// 优化") and c624cf7 ("fix: 启动测试邮件"). Messages are captured by a local,
// in-process SMTP fixture: no real SMTP server is ever contacted. The expected
// values are derived from the historical diffs, not from the current template
// body, so these are semantic properties rather than snapshots.

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"math/rand"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// Local SMTP capture fixture
// ---------------------------------------------------------------------------

type capturedSMTPMessage struct {
	mailFrom string
	rcptTo   []string
	raw      []byte
}

type smtpCaptureServer struct {
	host string
	port int
	mu   sync.Mutex
	msgs []capturedSMTPMessage
}

func newSMTPCaptureServer(t *testing.T) *smtpCaptureServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for SMTP fixture: %v", err)
	}
	host, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("split SMTP fixture address: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse SMTP fixture port %q: %v", portText, err)
	}
	server := &smtpCaptureServer{host: host, port: port}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go server.serveConn(conn)
		}
	}()
	t.Cleanup(func() { _ = listener.Close() })
	return server
}

func (s *smtpCaptureServer) serveConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	reader := textproto.NewReader(bufio.NewReader(conn))
	writer := bufio.NewWriter(conn)
	reply := func(line string) {
		_, _ = writer.WriteString(line + "\r\n")
		_ = writer.Flush()
	}

	var from string
	var to []string
	reply("220 localhost ESMTP historical-fixture")
	for {
		line, err := reader.ReadLine()
		if err != nil {
			return
		}
		upper := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(upper, "EHLO"):
			reply("250-localhost")
			reply("250 PIPELINING")
		case strings.HasPrefix(upper, "HELO"):
			reply("250 localhost")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			from = parseSMTPPath(line[strings.Index(line, ":")+1:])
			reply("250 2.1.0 Ok")
		case strings.HasPrefix(upper, "RCPT TO:"):
			to = append(to, parseSMTPPath(line[strings.Index(line, ":")+1:]))
			reply("250 2.1.5 Ok")
		case upper == "DATA":
			reply("354 End data with <CR><LF>.<CR><LF>")
			raw, err := io.ReadAll(reader.DotReader())
			if err != nil {
				return
			}
			s.mu.Lock()
			s.msgs = append(s.msgs, capturedSMTPMessage{
				mailFrom: from,
				rcptTo:   append([]string(nil), to...),
				raw:      raw,
			})
			s.mu.Unlock()
			from, to = "", nil
			reply("250 2.0.0 Ok: queued")
		case strings.HasPrefix(upper, "RSET"):
			from, to = "", nil
			reply("250 2.0.0 Ok")
		case strings.HasPrefix(upper, "NOOP"):
			reply("250 2.0.0 Ok")
		case strings.HasPrefix(upper, "QUIT"):
			reply("221 2.0.0 Bye")
			return
		default:
			reply("502 5.5.2 Command not recognized")
		}
	}
}

func parseSMTPPath(value string) string {
	value = strings.TrimSpace(value)
	if open := strings.IndexByte(value, '<'); open >= 0 {
		if close := strings.IndexByte(value[open:], '>'); close > 0 {
			return value[open+1 : open+close]
		}
	}
	if space := strings.IndexAny(value, " \t"); space >= 0 {
		return value[:space]
	}
	return value
}

func (s *smtpCaptureServer) snapshot() []capturedSMTPMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]capturedSMTPMessage, len(s.msgs))
	copy(out, s.msgs)
	return out
}

// ---------------------------------------------------------------------------
// MIME decoding helpers
// ---------------------------------------------------------------------------

func decodeSMTPMessage(t *testing.T, raw []byte) (mail.Header, string) {
	t.Helper()
	message, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse captured MIME message: %v", err)
	}
	var reader io.Reader = message.Body
	switch strings.ToLower(strings.TrimSpace(message.Header.Get("Content-Transfer-Encoding"))) {
	case "quoted-printable":
		reader = quotedprintable.NewReader(message.Body)
	case "base64":
		reader = base64.NewDecoder(base64.StdEncoding, message.Body)
	case "", "7bit", "8bit":
	default:
		t.Fatalf("unexpected Content-Transfer-Encoding %q", message.Header.Get("Content-Transfer-Encoding"))
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("decode captured body: %v", err)
	}
	return message.Header, string(body)
}

func decodeMIMEHeader(t *testing.T, value string) string {
	t.Helper()
	decoded, err := (&mime.WordDecoder{}).DecodeHeader(value)
	if err != nil {
		t.Fatalf("decode MIME header %q: %v", value, err)
	}
	return decoded
}

func assertHTMLMessageHeader(t *testing.T, header mail.Header) {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("parse Content-Type %q: %v", header.Get("Content-Type"), err)
	}
	if mediaType != "text/html" {
		t.Fatalf("Content-Type media type = %q, want text/html", mediaType)
	}
	if !strings.EqualFold(params["charset"], "UTF-8") {
		t.Fatalf("Content-Type charset = %q, want UTF-8", params["charset"])
	}
}

func assertSMTPEnvelope(t *testing.T, message capturedSMTPMessage, from string, to []string) {
	t.Helper()
	if message.mailFrom != from {
		t.Fatalf("MAIL FROM = %q, want %q", message.mailFrom, from)
	}
	if len(message.rcptTo) != len(to) {
		t.Fatalf("RCPT TO count = %d (%v), want %d (%v)", len(message.rcptTo), message.rcptTo, len(to), to)
	}
	for i := range to {
		if message.rcptTo[i] != to[i] {
			t.Fatalf("RCPT TO[%d] = %q, want %q", i, message.rcptTo[i], to[i])
		}
	}
}

func headerRecipients(t *testing.T, header mail.Header) []string {
	t.Helper()
	var recipients []string
	for _, value := range header["To"] {
		decoded := decodeMIMEHeader(t, value)
		addresses, err := mail.ParseAddressList(decoded)
		if err != nil {
			t.Fatalf("parse To header %q: %v", decoded, err)
		}
		for _, address := range addresses {
			recipients = append(recipients, address.Address)
		}
	}
	return recipients
}

func assertNoFormattingArtifacts(t *testing.T, parts ...string) {
	t.Helper()
	for _, part := range parts {
		for _, artifact := range []string{"%!", "%s", "%d"} {
			if strings.Contains(part, artifact) {
				t.Fatalf("rendered email contains formatting artifact %q", artifact)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// c624cf7 "fix: 启动测试邮件"
// ---------------------------------------------------------------------------

type startupEmailSeed struct {
	to        []string
	interval  int
	cron      string
	feeds     []RSSFeed
	legacyURL string
	keywords  KeywordList
}

func historicalStartupEmailSeeds() []startupEmailSeed {
	return []startupEmailSeed{
		{
			to:       []string{"ops@example.com"},
			interval: 30,
			feeds:    []RSSFeed{{ID: "ns", Name: "NodeSeek", URL: "https://example.com/rss"}},
			keywords: KeywordList{{Text: "德鸡"}, {Text: "Claude Code"}},
		},
		{
			to:       []string{"a@example.com", "b@example.com"},
			cron:     "*/5 * * * *",
			feeds:    []RSSFeed{{ID: "ns", Name: "NodeSeek", URL: "https://example.com/rss"}, {ID: "ld", Name: "Linux.DO", URL: "https://example.com/ld"}},
			keywords: KeywordList{{Text: "搬瓦工", Source: "ns"}, {Text: "Codex", Source: "ld"}, {Text: "V.PS"}},
		},
		{
			to:        []string{"legacy@example.com"},
			legacyURL: "https://example.com/legacy.xml",
			keywords:  KeywordList{{Text: "绿云"}},
		},
	}
}

// TestHistoricalStartupTestEmailProperties pins c624cf7: when email is enabled
// the program sends exactly one startup test message that carries the current
// configuration and is valid UTF-8 HTML.
// Historical counterexample: before c624cf7 no startup email existed at all,
// so a broken SMTP setup stayed silent until the first matching post.
// Variable inputs: interval/cron/none scheduling, one or two feeds, legacy
// single-URL config, one or more recipients, sourced and unsourced keywords.
// Expectation: one MIME text/html message to every configured recipient with
// the real configuration values rendered in the body.
func TestHistoricalStartupTestEmailProperties(t *testing.T) {
	for i, seed := range historicalStartupEmailSeeds() {
		t.Run(fmt.Sprintf("seed-%d", i), func(t *testing.T) {
			server := newSMTPCaptureServer(t)
			var cfg Config
			cfg.SMTP.Host = server.host
			cfg.SMTP.Port = server.port
			cfg.Email.From = "monitor@example.com"
			cfg.Email.To = append([]string(nil), seed.to...)
			cfg.RSS.IntervalSeconds = seed.interval
			cfg.RSS.Cron = seed.cron
			cfg.RSS.URL = seed.legacyURL
			cfg.RSS.Feeds = append([]RSSFeed(nil), seed.feeds...)
			cfg.Keywords = append(KeywordList(nil), seed.keywords...)
			withTestConfig(t, cfg)

			before := time.Now()
			if err := sendTestEmail(); err != nil {
				t.Fatalf("sendTestEmail: %v", err)
			}
			after := time.Now()

			messages := server.snapshot()
			if len(messages) != 1 {
				t.Fatalf("startup test sent %d messages, want exactly 1", len(messages))
			}
			assertSMTPEnvelope(t, messages[0], cfg.Email.From, seed.to)
			header, body := decodeSMTPMessage(t, messages[0].raw)
			assertHTMLMessageHeader(t, header)

			if got := headerRecipients(t, header); strings.Join(got, ",") != strings.Join(seed.to, ",") {
				t.Fatalf("To header = %v, want %v", got, seed.to)
			}
			if got := decodeMIMEHeader(t, header.Get("From")); got != cfg.Email.From {
				t.Fatalf("From header = %q, want %q", got, cfg.Email.From)
			}
			subject := decodeMIMEHeader(t, header.Get("Subject"))
			if !strings.Contains(subject, "启动测试邮件") {
				t.Fatalf("subject %q does not identify the startup test email", subject)
			}

			effectiveFeeds := cfg.RSS.Feeds
			if len(effectiveFeeds) == 0 && cfg.RSS.URL != "" {
				effectiveFeeds = []RSSFeed{{ID: "ns", Name: "NodeSeek", URL: cfg.RSS.URL}}
			}
			for _, feed := range effectiveFeeds {
				if want := fmt.Sprintf("%s (%s)", feed.Name, feed.URL); !strings.Contains(body, want) {
					t.Errorf("startup body is missing feed %q", want)
				}
			}
			for _, keyword := range seed.keywords {
				source := keyword.Source
				if source == "" {
					source = "all"
				}
				if want := fmt.Sprintf("[%s] %s", source, keyword.Text); !strings.Contains(body, want) {
					t.Errorf("startup body is missing keyword %q", want)
				}
			}
			var wantSchedule string
			switch {
			case seed.interval > 0:
				wantSchedule = fmt.Sprintf("每 %d 秒执行一次", seed.interval)
			case seed.cron != "":
				wantSchedule = "Cron: " + seed.cron
			default:
				wantSchedule = "未配置"
			}
			if !strings.Contains(body, wantSchedule) {
				t.Errorf("startup body is missing schedule %q", wantSchedule)
			}
			if !strings.Contains(body, strings.Join(seed.to, ", ")) {
				t.Errorf("startup body is missing recipients %q", strings.Join(seed.to, ", "))
			}
			for _, marker := range []string{
				`<meta name="viewport"`,
				"程序启动成功",
				`class="status success"`,
				"RSS 源",
				"监控关键词",
				"执行频率",
				"收件人",
			} {
				if !strings.Contains(body, marker) {
					t.Errorf("startup body is missing structural marker %q", marker)
				}
			}
			assertNoFormattingArtifacts(t, body, subject)
			assertStartupTimestamp(t, body, before, after)
		})
	}
}

func assertStartupTimestamp(t *testing.T, body string, before, after time.Time) {
	t.Helper()
	re := regexp.MustCompile(`\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}`)
	for _, match := range re.FindAllString(body, -1) {
		stamp, err := time.ParseInLocation("2006-01-02 15:04:05", match, time.Local)
		if err != nil {
			continue
		}
		if !stamp.Before(before.Add(-time.Second)) && !stamp.After(after.Add(time.Second)) {
			return
		}
	}
	t.Fatalf("startup body has no timestamp within [%v, %v]", before, after)
}

// ---------------------------------------------------------------------------
// cad876b "fix: 邮件模板优化"
// ---------------------------------------------------------------------------

type notificationEmailSeed struct {
	item            Item
	keywords        []string
	feed            RSSFeed
	subjectTemplate string
	to              []string
}

func historicalNotificationEmailSeeds() []notificationEmailSeed {
	seeds := []notificationEmailSeed{
		{
			item: Item{
				Title:       "Claude Code 发布 0.5",
				Description: "新版本带来了更好的终端体验",
				Link:        "https://example.com/post/1",
				PubDate:     "Mon, 02 Jan 2006 15:04:05 GMT",
				Category:    "技术",
				Creator:     "plain-author",
				DCCreator:   "dc-author",
			},
			keywords:        []string{"Claude Code", "发布"},
			feed:            RSSFeed{ID: "ns", Name: "NodeSeek", URL: "https://example.com/rss"},
			subjectTemplate: "[{source}] {title}",
			to:              []string{"ops@example.com"},
		},
		{
			item: Item{
				Title:       "搬瓦工 补货 快讯",
				Description: "限量套餐已补货，先到先得",
				Link:        "https://example.com/post/2",
				PubDate:     "Tue, 03 Jan 2006 16:05:06 GMT",
				Category:    "优惠",
				Creator:     "plain-only",
			},
			keywords:        []string{"补货"},
			feed:            RSSFeed{ID: "ld", Name: "Linux.DO", URL: "https://example.com/ld"},
			subjectTemplate: "RSS: {title}",
			to:              []string{"a@example.com", "b@example.com"},
		},
	}

	rng := rand.New(rand.NewSource(20251211))
	vocabulary := []string{"Claude", "Code", "Codex", "搬瓦工", "优惠", "德鸡", "绿云", "VPS", "补货", "NodeSeek", "测速"}
	for i := 0; i < 4; i++ {
		a := vocabulary[rng.Intn(len(vocabulary))]
		b := vocabulary[rng.Intn(len(vocabulary))]
		c := vocabulary[rng.Intn(len(vocabulary))]
		seeds = append(seeds, notificationEmailSeed{
			item: Item{
				Title:       a + " " + b + " 第" + strconv.Itoa(i) + "期",
				Description: "关于 " + c + " 的最新讨论",
				Link:        fmt.Sprintf("https://example.com/generated/%d", i),
				PubDate:     "Wed, 04 Jan 2006 17:06:07 GMT",
				Category:    c,
				Creator:     "author-" + strconv.Itoa(i),
				DCCreator:   "dc-author-" + strconv.Itoa(i),
			},
			keywords:        []string{a + " " + b},
			feed:            RSSFeed{ID: "ns", Name: "NodeSeek", URL: "https://example.com/rss"},
			subjectTemplate: "[{source}] {title}",
			to:              []string{"generated@example.com"},
		})
	}
	return seeds
}

// TestHistoricalNotificationEmailProperties pins cad876b: the notification
// email keeps the documented semantic content and the redesigned structural
// skeleton (viewport meta, h1 header, labeled sections) without freezing the
// whole template.
// Historical counterexample: the pre-cad876b body used the old colorful layout
// with an h2 header and no viewport meta, and its CSS held "%%" escapes that
// only rendered correctly through fmt.Sprintf.
// Variable inputs: generated titles/descriptions/categories/authors plus a
// dc:creator seed and a multi-recipient seed.
// Expectation: one text/html message per send whose decoded body contains the
// real item values, keyword chips and the cad876b structure markers.
func TestHistoricalNotificationEmailProperties(t *testing.T) {
	for i, seed := range historicalNotificationEmailSeeds() {
		t.Run(fmt.Sprintf("seed-%d", i), func(t *testing.T) {
			server := newSMTPCaptureServer(t)
			var cfg Config
			cfg.SMTP.Host = server.host
			cfg.SMTP.Port = server.port
			cfg.Email.From = "monitor@example.com"
			cfg.Email.To = append([]string(nil), seed.to...)
			cfg.Email.Subject = seed.subjectTemplate
			withTestConfig(t, cfg)

			if err := sendEmail(seed.item, seed.keywords, seed.feed); err != nil {
				t.Fatalf("sendEmail: %v", err)
			}
			messages := server.snapshot()
			if len(messages) != 1 {
				t.Fatalf("notification sent %d messages, want exactly 1", len(messages))
			}
			assertSMTPEnvelope(t, messages[0], cfg.Email.From, seed.to)
			header, body := decodeSMTPMessage(t, messages[0].raw)
			assertHTMLMessageHeader(t, header)
			if got := headerRecipients(t, header); strings.Join(got, ",") != strings.Join(seed.to, ",") {
				t.Fatalf("To header = %v, want %v", got, seed.to)
			}

			subject := decodeMIMEHeader(t, header.Get("Subject"))
			wantSubject := strings.NewReplacer("{title}", seed.item.Title, "{source}", seed.feed.Name).Replace(seed.subjectTemplate)
			if subject != wantSubject {
				t.Fatalf("subject = %q, want %q (placeholders must be replaced)", subject, wantSubject)
			}
			if strings.ContainsAny(subject, "{}") {
				t.Fatalf("subject %q still contains template braces", subject)
			}

			expectedAuthor := seed.item.Creator
			if seed.item.DCCreator != "" {
				expectedAuthor = seed.item.DCCreator
			}
			values := map[string]string{
				"title":       seed.item.Title,
				"description": seed.item.Description,
				"link":        seed.item.Link,
				"pubDate":     seed.item.PubDate,
				"category":    seed.item.Category,
				"author":      expectedAuthor,
				"feed":        seed.feed.Name,
			}
			for label, value := range values {
				if value == "" {
					continue
				}
				if !strings.Contains(body, value) {
					t.Errorf("notification body is missing %s %q", label, value)
				}
			}
			if seed.item.DCCreator != "" && seed.item.Creator != "" && seed.item.Creator != seed.item.DCCreator &&
				!strings.Contains(seed.item.DCCreator, seed.item.Creator) {
				if strings.Contains(body, seed.item.Creator) {
					t.Errorf("notification body must prefer dc:creator %q over creator %q",
						seed.item.DCCreator, seed.item.Creator)
				}
			}
			if !strings.Contains(body, "<h1>"+seed.item.Title+"</h1>") {
				t.Errorf("notification body must render the title as an h1 header")
			}
			for _, keyword := range seed.keywords {
				chip := fmt.Sprintf(`<span class="keywords">%s</span>`, keyword)
				if !strings.Contains(body, chip) {
					t.Errorf("notification body is missing keyword chip %q", chip)
				}
			}
			for _, marker := range []string{
				`<meta name="viewport"`,
				"box-sizing: border-box",
				"匹配关键词",
				"发布时间",
				"作者",
				"分类",
				"内容摘要",
				"查看完整内容",
				`href="` + seed.item.Link + `"`,
			} {
				if !strings.Contains(body, marker) {
					t.Errorf("notification body is missing structural marker %q", marker)
				}
			}
			if strings.Contains(body, "%%") {
				t.Error("notification body contains an unrendered %% escape from the old template")
			}
			assertNoFormattingArtifacts(t, body, subject)
		})
	}
}

// ---------------------------------------------------------------------------
// 524a00b sent-cache compatibility, exercised through real checkRSS runs and
// a local RSS server. The SMTP fixture observes whether a notification was
// actually sent; the cache map observes the key migration.
// ---------------------------------------------------------------------------

type cacheCompatibilityCase struct {
	name        string
	feeds       []RSSFeed
	cached      map[string]time.Time
	wantCached  map[string]time.Time
	wantNew     []string
	wantGone    []string
	wantSends   int
	wantSubject string
}

// TestHistoricalSentCacheCompatibilityProperties pins the two compatibility
// rules from 524a00b: an unprefixed legacy key is migrated to "<feed>:<guid>"
// without re-notifying, and deduplication is feed-scoped so equal GUIDs in two
// feeds remain independent.
// Historical counterexample: pre-multi-feed installs stored bare GUID keys, and
// treating those as feed-scoped (or vice versa) either re-spams old posts or
// silently drops posts from the second feed.
// Variable inputs: legacy vs prefixed keys, one vs two feeds sharing a GUID,
// and a fresh item.
// Expectation: exact cache state and notification count per case.
func TestHistoricalSentCacheCompatibilityProperties(t *testing.T) {
	legacyTime := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	feeds := []RSSFeed{
		{ID: "ns", Name: "NodeSeek", URL: "http://127.0.0.1/rss"},
		{ID: "ld", Name: "Linux.DO", URL: "http://127.0.0.1/rss"},
	}
	cases := []cacheCompatibilityCase{
		{
			name:       "legacy-key-migrates-without-resend",
			feeds:      feeds[:1],
			cached:     map[string]time.Time{"guid-1": legacyTime},
			wantCached: map[string]time.Time{"ns:guid-1": legacyTime},
			wantGone:   []string{"guid-1"},
			wantSends:  0,
		},
		{
			name:       "prefixed-key-suppresses",
			feeds:      feeds[:1],
			cached:     map[string]time.Time{"ns:guid-1": legacyTime},
			wantCached: map[string]time.Time{"ns:guid-1": legacyTime},
			wantSends:  0,
		},
		{
			name:        "fresh-item-notifies-once",
			feeds:       feeds[:1],
			cached:      map[string]time.Time{},
			wantNew:     []string{"ns:guid-1"},
			wantSends:   1,
			wantSubject: "NodeSeek",
		},
		{
			name:        "feed-scoped-dedup",
			feeds:       feeds,
			cached:      map[string]time.Time{"ns:guid-1": legacyTime},
			wantCached:  map[string]time.Time{"ns:guid-1": legacyTime},
			wantNew:     []string{"ld:guid-1"},
			wantSends:   1,
			wantSubject: "Linux.DO",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			smtpServer := newSMTPCaptureServer(t)
			fixture := historicalRSSFixture(t)
			rssServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/xml")
				_, _ = w.Write(fixture)
			}))
			t.Cleanup(rssServer.Close)

			var cfg Config
			cfg.RSS.Feeds = append([]RSSFeed(nil), tc.feeds...)
			for i := range cfg.RSS.Feeds {
				cfg.RSS.Feeds[i].URL = rssServer.URL
			}
			cfg.Keywords = KeywordList{{Text: "claude code"}}
			cfg.SMTP.Host = smtpServer.host
			cfg.SMTP.Port = smtpServer.port
			cfg.Email.From = "monitor@example.com"
			cfg.Email.To = []string{"ops@example.com"}
			cfg.Email.Subject = "[{source}] {title}"
			cfg.CacheFile = "sent_cache.json"
			withTestConfig(t, cfg)
			withIsolatedSentCache(t)

			cacheMu.Lock()
			for key, value := range tc.cached {
				sentCache.Items[key] = value
			}
			cacheMu.Unlock()

			oldClient := rssClient
			rssClient = &http.Client{Timeout: 5 * time.Second}
			t.Cleanup(func() { rssClient = oldClient })

			if err := checkRSS(); err != nil {
				t.Fatalf("checkRSS: %v", err)
			}

			if messages := smtpServer.snapshot(); len(messages) != tc.wantSends {
				t.Fatalf("checkRSS sent %d notifications, want %d", len(messages), tc.wantSends)
			} else if tc.wantSends > 0 {
				header, _ := decodeSMTPMessage(t, messages[0].raw)
				subject := decodeMIMEHeader(t, header.Get("Subject"))
				if !strings.Contains(subject, tc.wantSubject) {
					t.Fatalf("notification subject %q does not identify feed %q", subject, tc.wantSubject)
				}
			}

			for key, want := range tc.wantCached {
				got, ok := lookupSentCache(key)
				if !ok {
					t.Fatalf("cache entry %q is missing after checkRSS", key)
				}
				if !got.Equal(want) {
					t.Fatalf("cache entry %q timestamp = %v, want preserved %v", key, got, want)
				}
			}
			for _, key := range tc.wantNew {
				if _, ok := lookupSentCache(key); !ok {
					t.Fatalf("cache entry %q was not recorded", key)
				}
			}
			for _, key := range tc.wantGone {
				if _, ok := lookupSentCache(key); ok {
					t.Fatalf("legacy cache entry %q was not migrated away", key)
				}
			}
		})
	}
}

func lookupSentCache(key string) (time.Time, bool) {
	cacheMu.RLock()
	defer cacheMu.RUnlock()
	value, ok := sentCache.Items[key]
	return value, ok
}

func historicalRSSFixture(t *testing.T) []byte {
	t.Helper()
	type fixtureItem struct {
		Title       string `xml:"title"`
		Description string `xml:"description"`
		GUID        string `xml:"guid"`
		Link        string `xml:"link"`
		PubDate     string `xml:"pubDate"`
	}
	doc := struct {
		XMLName xml.Name `xml:"rss"`
		Channel struct {
			Title string        `xml:"title"`
			Items []fixtureItem `xml:"item"`
		} `xml:"channel"`
	}{}
	doc.Channel.Title = "historical fixture"
	doc.Channel.Items = []fixtureItem{{
		Title:       "Claude Code 新帖",
		Description: "包含 claude code 的讨论",
		GUID:        "guid-1",
		Link:        "https://example.com/post/guid-1",
		PubDate:     "Mon, 02 Jan 2006 15:04:05 GMT",
	}}
	data, err := xml.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal RSS fixture: %v", err)
	}
	return data
}
