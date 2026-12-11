package main

// Property tests for cad876b ("fix: 邮件模板优化") and c624cf7 ("fix: 启动测试
// 邮件"). A minimal local SMTP fixture captures the wire message; no real SMTP
// server is contacted. Expectations come from the historical diffs and the
// values fed into each send, not from the current template body.

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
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

type capturedMail struct {
	from string
	to   []string
	raw  []byte
}

type mailCapture struct {
	host string
	port int
	mu   sync.Mutex
	msgs []capturedMail
}

func newMailCapture(t *testing.T) *mailCapture {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	host, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("split address: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse port: %v", err)
	}
	capture := &mailCapture{host: host, port: port}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go capture.serve(conn)
		}
	}()
	t.Cleanup(func() { _ = listener.Close() })
	return capture
}

func (c *mailCapture) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	reader := textproto.NewReader(bufio.NewReader(conn))
	writer := bufio.NewWriter(conn)
	reply := func(line string) { _, _ = writer.WriteString(line + "\r\n"); _ = writer.Flush() }
	reply("220 localhost ESMTP fixture")
	var from string
	var to []string
	for {
		line, err := reader.ReadLine()
		if err != nil {
			return
		}
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"):
			reply("250-localhost")
			reply("250 PIPELINING")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			from = smtpPath(line[strings.Index(line, ":")+1:])
			reply("250 Ok")
		case strings.HasPrefix(upper, "RCPT TO:"):
			to = append(to, smtpPath(line[strings.Index(line, ":")+1:]))
			reply("250 Ok")
		case upper == "DATA":
			reply("354 End data with <CR><LF>.<CR><LF>")
			raw, err := io.ReadAll(reader.DotReader())
			if err != nil {
				return
			}
			c.mu.Lock()
			c.msgs = append(c.msgs, capturedMail{from: from, to: append([]string(nil), to...), raw: raw})
			c.mu.Unlock()
			from, to = "", nil
			reply("250 Ok")
		case strings.HasPrefix(upper, "QUIT"):
			reply("221 Bye")
			return
		default:
			reply("250 Ok")
		}
	}
}

func smtpPath(value string) string {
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

func (c *mailCapture) snapshot() []capturedMail {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]capturedMail(nil), c.msgs...)
}

func readMail(t *testing.T, raw []byte) (mail.Header, string) {
	t.Helper()
	message, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse MIME message: %v", err)
	}
	var reader io.Reader = message.Body
	switch strings.ToLower(strings.TrimSpace(message.Header.Get("Content-Transfer-Encoding"))) {
	case "quoted-printable":
		reader = quotedprintable.NewReader(message.Body)
	case "base64":
		reader = base64.NewDecoder(base64.StdEncoding, message.Body)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("decode body: %v", err)
	}
	return message.Header, string(body)
}

func decodeHeader(t *testing.T, value string) string {
	t.Helper()
	decoded, err := (&mime.WordDecoder{}).DecodeHeader(value)
	if err != nil {
		t.Fatalf("decode header %q: %v", value, err)
	}
	return decoded
}

func requireHTMLMail(t *testing.T, header mail.Header) {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil || mediaType != "text/html" || !strings.EqualFold(params["charset"], "UTF-8") {
		t.Fatalf("Content-Type = %q, want text/html; charset=UTF-8", header.Get("Content-Type"))
	}
}

func noSprintfArtifacts(t *testing.T, parts ...string) {
	t.Helper()
	for _, part := range parts {
		for _, artifact := range []string{"%!", "%s"} {
			if strings.Contains(part, artifact) {
				t.Fatalf("rendered email contains %q", artifact)
			}
		}
	}
}

// TestHistoricalStartupEmailProperties pins c624cf7: exactly one startup test
// message carrying the real configuration, sent as UTF-8 HTML.
// Counterexample: before c624cf7 no startup email existed, so a broken SMTP
// setup stayed silent until the first matching post.
func TestHistoricalStartupEmailProperties(t *testing.T) {
	for _, tc := range []struct {
		name      string
		interval  int
		cron      string
		schedule  string
		feedCount int
		toCount   int
	}{
		{"interval", 60, "", "每 60 秒执行一次", 2, 2},
		{"cron", 0, "*/5 * * * *", "Cron: */5 * * * *", 1, 1},
		{"unscheduled", 0, "", "未配置", 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture := newMailCapture(t)
			var cfg Config
			cfg.SMTP.Host, cfg.SMTP.Port = capture.host, capture.port
			cfg.Email.From, cfg.Email.To = "monitor@example.com", []string{"ops@example.com", "oncall@example.com"}
			cfg.Email.To = cfg.Email.To[:tc.toCount]
			cfg.RSS.IntervalSeconds, cfg.RSS.Cron = tc.interval, tc.cron
			cfg.RSS.Feeds = []RSSFeed{
				{ID: "ns", Name: "NodeSeek", URL: "https://example.com/rss"},
				{ID: "ld", Name: "Linux.DO", URL: "https://example.com/ld"},
			}
			cfg.RSS.Feeds = cfg.RSS.Feeds[:tc.feedCount]
			cfg.Keywords = KeywordList{{Text: "德鸡"}, {Text: "Claude Code", Source: "ns"}}
			withTestConfig(t, cfg)

			before := time.Now()
			if err := sendTestEmail(); err != nil {
				t.Fatalf("sendTestEmail: %v", err)
			}
			after := time.Now()
			messages := capture.snapshot()
			if len(messages) != 1 {
				t.Fatalf("startup sent %d messages, want 1", len(messages))
			}
			if messages[0].from != cfg.Email.From || strings.Join(messages[0].to, ",") != strings.Join(cfg.Email.To, ",") {
				t.Fatalf("envelope = %q -> %v, want %q -> %v", messages[0].from, messages[0].to, cfg.Email.From, cfg.Email.To)
			}
			header, body := readMail(t, messages[0].raw)
			requireHTMLMail(t, header)
			subject := decodeHeader(t, header.Get("Subject"))
			if !strings.Contains(subject, "启动测试邮件") {
				t.Fatalf("subject %q does not identify the startup test", subject)
			}
			for _, feed := range cfg.RSS.Feeds {
				if want := fmt.Sprintf("%s (%s)", feed.Name, feed.URL); !strings.Contains(body, want) {
					t.Errorf("startup body is missing feed %q", want)
				}
			}
			for _, keyword := range cfg.Keywords {
				source := keyword.Source
				if source == "" {
					source = "all"
				}
				if want := fmt.Sprintf("[%s] %s", source, keyword.Text); !strings.Contains(body, want) {
					t.Errorf("startup body is missing keyword %q", want)
				}
			}
			for _, want := range []string{
				tc.schedule, strings.Join(cfg.Email.To, ", "),
				`<meta name="viewport"`, "程序启动成功", "执行频率",
			} {
				if !strings.Contains(body, want) {
					t.Errorf("startup body is missing %q", want)
				}
			}
			assertTimestampWithin(t, body, before, after)
			noSprintfArtifacts(t, body, subject)
		})
	}
}

func assertTimestampWithin(t *testing.T, body string, before, after time.Time) {
	t.Helper()
	re := regexp.MustCompile(`\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}`)
	for _, match := range re.FindAllString(body, -1) {
		stamp, err := time.ParseInLocation("2006-01-02 15:04:05", match, time.Local)
		if err == nil && !stamp.Before(before.Add(-time.Second)) && !stamp.After(after.Add(time.Second)) {
			return
		}
	}
	t.Fatalf("startup body has no timestamp within [%v, %v]", before, after)
}

// TestHistoricalNotificationEmailProperties pins cad876b: the redesigned
// notification mail keeps the semantic fields and the added structure
// (viewport, h1 header, labeled sections) without snapshotting the template.
func TestHistoricalNotificationEmailProperties(t *testing.T) {
	for _, tc := range []struct {
		source, feed, title, dc, author string
		keywords                        []string
	}{
		{"ns", "NodeSeek", "Claude Code 发布 0.5", "dc-author", "dc-author", []string{"Claude Code", "发布"}},
		{"ld", "Linux.DO", "Release 1.7", "", "plain-author", []string{"Release"}},
	} {
		t.Run(tc.source, func(t *testing.T) {
			capture := newMailCapture(t)
			item := Item{
				Title: tc.title, Description: "新版本带来了更好的终端体验",
				Link: "https://example.com/post/" + tc.source, PubDate: "Mon, 02 Jan 2006 15:04:05 GMT",
				Category: "技术", Creator: "plain-author", DCCreator: tc.dc,
			}
			feed := RSSFeed{ID: tc.source, Name: tc.feed}
			keywords := tc.keywords
			var cfg Config
			cfg.SMTP.Host, cfg.SMTP.Port = capture.host, capture.port
			cfg.Email.From, cfg.Email.To = "monitor@example.com", []string{"ops@example.com", "oncall@example.com"}
			cfg.Email.Subject = "[{source}] {title}"
			withTestConfig(t, cfg)

			if err := sendEmail(item, keywords, feed); err != nil {
				t.Fatalf("sendEmail: %v", err)
			}
			messages := capture.snapshot()
			if len(messages) != 1 {
				t.Fatalf("notification sent %d messages, want 1", len(messages))
			}
			if messages[0].from != cfg.Email.From || strings.Join(messages[0].to, ",") != strings.Join(cfg.Email.To, ",") {
				t.Fatalf("envelope = %q -> %v, want %q -> %v", messages[0].from, messages[0].to, cfg.Email.From, cfg.Email.To)
			}
			header, body := readMail(t, messages[0].raw)
			requireHTMLMail(t, header)
			subject := decodeHeader(t, header.Get("Subject"))
			if want := "[" + tc.feed + "] " + tc.title; subject != want || strings.ContainsAny(subject, "{}") {
				t.Fatalf("subject = %q, want %q", subject, want)
			}
			for label, value := range map[string]string{
				"title": item.Title, "description": item.Description, "link": item.Link, "pubDate": item.PubDate,
				"category": item.Category, "author": tc.author, "feed": feed.Name,
			} {
				if !strings.Contains(body, value) {
					t.Errorf("notification body is missing %s %q", label, value)
				}
			}
			if tc.dc != "" && strings.Contains(body, item.Creator) {
				t.Errorf("body must prefer dc:creator %q over creator %q", item.DCCreator, item.Creator)
			}
			for _, keyword := range keywords {
				if chip := fmt.Sprintf(`<span class="keywords">%s</span>`, keyword); !strings.Contains(body, chip) {
					t.Errorf("notification body is missing keyword chip %q", chip)
				}
			}
			for _, marker := range []string{
				`<meta name="viewport"`, "<h1>" + item.Title + "</h1>", "匹配关键词",
				"内容摘要", "查看完整内容", `href="` + item.Link + `"`,
			} {
				if !strings.Contains(body, marker) {
					t.Errorf("notification body is missing %q", marker)
				}
			}
			if strings.Contains(body, "%%") {
				t.Error("body contains an unrendered %% escape from the old template")
			}
			noSprintfArtifacts(t, body, subject)
		})
	}
}

// TestHistoricalSentCacheCompatibilityProperties pins 524a00b's two cache
// compatibility rules in one checkRSS run: a legacy bare GUID key migrates to
// "<feed>:<guid>" without notifying for that feed, while deduplication stays
// feed-scoped so the second feed still notifies for its own copy.
// Counterexample: bare-GUID dedup either re-spams the first feed or silently
// suppresses the second. Uses the existing testRSSXML fixture (rss_test.go).
func TestHistoricalSentCacheCompatibilityProperties(t *testing.T) {
	capture := newMailCapture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, testRSSXML)
	}))
	t.Cleanup(server.Close)

	legacyTime := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	var cfg Config
	cfg.RSS.Feeds = []RSSFeed{{ID: "ns", Name: "NodeSeek", URL: server.URL}, {ID: "ld", Name: "Linux.DO", URL: server.URL}}
	cfg.Keywords = KeywordList{{Text: "搬瓦工"}}
	cfg.SMTP.Host, cfg.SMTP.Port = capture.host, capture.port
	cfg.Email.From, cfg.Email.To = "monitor@example.com", []string{"ops@example.com"}
	cfg.Email.Subject = "[{source}] {title}"
	withTestConfig(t, cfg)

	cacheMu.RLock()
	saved := sentCache
	cacheMu.RUnlock()
	resetSentCache()
	t.Cleanup(func() {
		cacheMu.Lock()
		sentCache = saved
		cacheMu.Unlock()
	})
	cacheMu.Lock()
	sentCache.Items["guid-1"] = legacyTime
	cacheMu.Unlock()

	oldClient := rssClient
	rssClient = &http.Client{Timeout: 5 * time.Second}
	t.Cleanup(func() { rssClient = oldClient })
	if err := checkRSS(); err != nil {
		t.Fatalf("checkRSS: %v", err)
	}

	messages := capture.snapshot()
	if len(messages) != 1 {
		t.Fatalf("checkRSS sent %d notifications, want exactly 1 (only the second feed)", len(messages))
	}
	header, _ := readMail(t, messages[0].raw)
	if subject := decodeHeader(t, header.Get("Subject")); !strings.Contains(subject, "Linux.DO") {
		t.Fatalf("subject %q does not identify the second feed", subject)
	}
	cacheMu.RLock()
	defer cacheMu.RUnlock()
	for key, want := range map[string]time.Time{"ns:guid-1": legacyTime} {
		if got, ok := sentCache.Items[key]; !ok || !got.Equal(want) {
			t.Fatalf("cache entry %q = %v (present=%v), want preserved %v", key, got, ok, want)
		}
	}
	if _, ok := sentCache.Items["ld:guid-1"]; !ok {
		t.Fatal("second feed's cache entry ld:guid-1 was not recorded")
	}
	if _, ok := sentCache.Items["guid-1"]; ok {
		t.Fatal("legacy bare GUID key was not migrated away")
	}
}
