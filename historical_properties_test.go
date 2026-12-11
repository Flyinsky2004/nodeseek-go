package main

// Property tests for bugs that are provably fixed in the visible history and
// still carry a behavior contract today. Every test names its commit, the
// historical counterexample it encodes, the variable inputs it generates, and
// the expectation it verifies. See docs/bug-properties.md for the full mapping.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------
// 6076927 "fix: 匹配规则"
// ---------------------------------------------------------------------------

// historicalKeywordVocabulary is a bounded, deterministic token pool shared by
// the generated cases and the fuzz seeds.
var historicalKeywordVocabulary = []string{
	"claude", "code", "codex", "vps", "node", "seek",
	"搬瓦工", "优惠", "德鸡", "绿云", "补货", "测速",
}

// oldMatcherMatch reproduces the pre-6076927 matcher: one case-sensitive
// substring check over the whole keyword, limited to a single field.
func oldMatcherMatch(title, description, keyword string) bool {
	return strings.Contains(title, keyword) || strings.Contains(description, keyword)
}

// TestHistoricalKeywordMatcherOldCounterexamples pins the concrete inputs the
// pre-6076927 matcher rejected. Commit: 6076927 ("fix: 匹配规则").
// Historical counterexample: "Claude Code" was only matched as one
// case-sensitive, single-space substring per field.
// Variable inputs: hand-picked case/whitespace/order/split variants.
// Expectation: each case still fails under the old algorithm and matches under
// the current contract.
func TestHistoricalKeywordMatcherOldCounterexamples(t *testing.T) {
	cases := []struct {
		name        string
		title       string
		description string
		keyword     string
	}{
		{name: "case", title: "claude code", keyword: "Claude Code"},
		{name: "double-space", title: "Claude  Code", keyword: "Claude Code"},
		{name: "word-order", title: "Code Claude", keyword: "Claude Code"},
		{name: "split-fields", title: "Claude", description: "Code", keyword: "Claude Code"},
		{name: "padded-keyword", title: "claude code", keyword: "  Claude    Code  "},
		{name: "chinese-order", title: "【优惠】搬瓦工", keyword: "搬瓦工 优惠"},
		{name: "uppercase-title", title: "CLAUDE CODE", keyword: "claude code"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if oldMatcherMatch(tc.title, tc.description, tc.keyword) {
				t.Fatalf("input no longer reproduces the pre-6076927 failure: title=%q description=%q keyword=%q",
					tc.title, tc.description, tc.keyword)
			}
			got := matchKeywords(tc.title, tc.description, []string{tc.keyword})
			if len(got) != 1 || got[0] != tc.keyword {
				t.Fatalf("matchKeywords(%q, %q, [%q]) = %v, want the keyword once",
					tc.title, tc.description, tc.keyword, got)
			}
		})
	}
}

// TestHistoricalKeywordMatcherBoundaries covers token placement at the edges of
// title/description and the documented substring (not word-boundary) semantics.
// Commit: 6076927.
func TestHistoricalKeywordMatcherBoundaries(t *testing.T) {
	cases := []struct {
		name        string
		title       string
		description string
		keyword     string
		want        bool
	}{
		{name: "token-at-start", title: "claude code 发布", keyword: "claude", want: true},
		{name: "token-at-end", title: "发布 claude", keyword: "claude", want: true},
		{name: "punctuation-adjacent", title: "【搬瓦工】补货", keyword: "搬瓦工", want: true},
		{name: "substring-not-word-boundary", title: "codex", keyword: "code", want: true},
		{name: "description-only", title: "", description: "claude code", keyword: "claude code", want: true},
		{name: "missing-token", title: "claude", description: "发布", keyword: "claude code", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := len(matchKeywords(tc.title, tc.description, []string{tc.keyword})) > 0
			if got != tc.want {
				t.Fatalf("matchKeywords(%q, %q, [%q]) matched=%v, want %v",
					tc.title, tc.description, tc.keyword, got, tc.want)
			}
		})
	}
}

// TestHistoricalKeywordMatcherGenerated exercises the documented 6076927 rules
// on deterministic generated inputs: every whitespace-separated token must
// appear, case-insensitively and in any order, across title or description;
// empty keywords never match. The oracle is a regexp search, deliberately not
// the same strings.Contains/Fields code path as the implementation.
func TestHistoricalKeywordMatcherGenerated(t *testing.T) {
	rng := rand.New(rand.NewSource(6076927))
	for i := 0; i < 60; i++ {
		var title, description, keyword string
		switch i % 3 {
		case 0: // phrase present in the title, possibly re-cased and re-spaced.
			a, b := pickHistoricalToken(rng), pickHistoricalToken(rng)
			keyword = randomKeywordCase(rng, a) + " " + randomKeywordCase(rng, b)
			title = joinWithRandomSpace(rng, randomKeywordCase(rng, a),
				randomKeywordCase(rng, b), randomKeywordCase(rng, pickHistoricalToken(rng)))
			description = randomMatcherPhrase(rng, 0, 2)
		case 1: // tokens split across title and description.
			a, b := pickHistoricalToken(rng), pickHistoricalToken(rng)
			keyword = a + " " + b
			title = randomMatcherPhrase(rng, 1, 3) + " " + randomKeywordCase(rng, a)
			description = randomKeywordCase(rng, b) + " " + randomMatcherPhrase(rng, 0, 2)
		default: // a token that cannot appear, so the item must not match.
			a := pickHistoricalToken(rng)
			keyword = a + " zz" + strconv.Itoa(rng.Intn(1000))
			title = randomMatcherPhrase(rng, 1, 4)
			description = randomMatcherPhrase(rng, 0, 2)
		}
		assertKeywordMatchProperties(t, title, description, keyword)
	}
}

// FuzzHistoricalKeywordMatcher fuzzes the 6076927 contract. Seeds are the
// historical counterexamples above, so a red test run starts from the exact
// inputs the old matcher failed on.
func FuzzHistoricalKeywordMatcher(f *testing.F) {
	seeds := [][3]string{
		{"CLAUDE CODE", "", "claude code"},
		{"Claude  Code", "", "Claude Code"},
		{"Code Claude", "", "Claude Code"},
		{"Claude", "Code", "Claude Code"},
		{"【优惠】搬瓦工", "", "搬瓦工 优惠"},
		{"绿云 VPS 补货", "搬瓦工 优惠", "vps 补货"},
		{"claude", "", "claude code"},
		{"", "", ""},
	}
	for _, seed := range seeds {
		f.Add(seed[0], seed[1], seed[2])
	}
	f.Fuzz(func(t *testing.T, title, description, keyword string) {
		if len(title)+len(description)+len(keyword) > 512 {
			t.Skip("bounded input size keeps the property cheap and deterministic")
		}
		if !utf8.ValidString(title) || !utf8.ValidString(description) || !utf8.ValidString(keyword) {
			t.Skip("invalid UTF-8 is out of the configured input domain")
		}
		assertKeywordMatchProperties(t, title, description, keyword)
	})
}

func assertKeywordMatchProperties(t *testing.T, title, description, keyword string) {
	t.Helper()
	matched := matchKeywords(title, description, []string{keyword})
	parts := strings.Fields(strings.ToLower(keyword))

	// Independent oracle for the documented rule. Only applied to text whose
	// runes fold case the same way in regexp and strings.ToLower (ASCII/Han).
	if plainCaseText(title + description + keyword) {
		want := len(parts) > 0
		for _, part := range parts {
			re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(part))
			if err != nil {
				t.Fatalf("compile oracle for token %q: %v", part, err)
			}
			if !re.MatchString(title) && !re.MatchString(description) {
				want = false
				break
			}
		}
		if got := len(matched) > 0; got != want {
			t.Fatalf("matchKeywords(%q, %q, [%q]) matched=%v, want %v (tokens=%q)",
				title, description, keyword, got, want, parts)
		}
	}

	// Duplicating a keyword must keep the match set and double the occurrences.
	duplicated := matchKeywords(title, description, []string{keyword, keyword})
	if len(duplicated) != 2*len(matched) {
		t.Fatalf("duplicate keyword changed multiplicity: base=%v duplicated=%v", matched, duplicated)
	}

	if len(parts) == 0 {
		if len(matched) != 0 {
			t.Fatalf("empty/whitespace keyword %q matched %v", keyword, matched)
		}
		return
	}

	// Whitespace tolerance and token-order independence.
	padded := "  " + strings.Join(parts, "  ") + "\t"
	if got, want := len(matchKeywords(title, description, []string{padded})) > 0, len(matched) > 0; got != want {
		t.Fatalf("padded keyword %q matched=%v, want %v", padded, got, want)
	}
	reversed := make([]string, len(parts))
	for i := range parts {
		reversed[len(parts)-1-i] = parts[i]
	}
	reordered := strings.Join(reversed, " ")
	if got, want := len(matchKeywords(title, description, []string{reordered})) > 0, len(matched) > 0; got != want {
		t.Fatalf("reordered keyword %q matched=%v, want %v", reordered, got, want)
	}

	// Case-insensitivity, restricted to inputs where ToUpper is length-stable.
	if isASCII(title) && isASCII(description) && isASCII(keyword) {
		upper := matchKeywords(strings.ToUpper(title), strings.ToUpper(description), []string{strings.ToUpper(keyword)})
		if got, want := len(upper) > 0, len(matched) > 0; got != want {
			t.Fatalf("upper-cased inputs matched=%v, want %v", got, want)
		}
	}
}

func pickHistoricalToken(rng *rand.Rand) string {
	return historicalKeywordVocabulary[rng.Intn(len(historicalKeywordVocabulary))]
}

func randomKeywordCase(rng *rand.Rand, token string) string {
	switch rng.Intn(3) {
	case 0:
		return strings.ToUpper(token)
	case 1:
		return upperFirst(token)
	default:
		return token
	}
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

func joinWithRandomSpace(rng *rand.Rand, tokens ...string) string {
	return strings.Join(tokens, [3]string{" ", "  ", "\t"}[rng.Intn(3)])
}

func randomMatcherPhrase(rng *rand.Rand, minTokens, maxTokens int) string {
	n := minTokens
	if maxTokens > minTokens {
		n += rng.Intn(maxTokens - minTokens + 1)
	}
	if n == 0 {
		return ""
	}
	tokens := make([]string, n)
	for i := range tokens {
		tokens[i] = randomKeywordCase(rng, pickHistoricalToken(rng))
	}
	return joinWithRandomSpace(rng, tokens...)
}

func plainCaseText(s string) bool {
	for _, r := range s {
		if r < utf8.RuneSelf || unicode.Is(unicode.Han, r) {
			continue
		}
		return false
	}
	return true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// 524a00b / efd531a historical compatibility surfaces
// ---------------------------------------------------------------------------

// TestHistoricalKeywordListCompatibility pins the pre-efd531a string-array
// config format that 524a00b kept working: ["kw"] must become [{text: kw}].
// Historical counterexample: the multi-feed release kept reading old
// config.json files, so a decoder that only accepted objects would break every
// existing install.
func TestHistoricalKeywordListCompatibility(t *testing.T) {
	rng := rand.New(rand.NewSource(52400))
	for i := 0; i < 20; i++ {
		n := rng.Intn(6)
		legacy := make([]string, n)
		for j := range legacy {
			legacy[j] = randomMatcherPhrase(rng, 1, 2)
		}
		data, err := json.Marshal(legacy)
		if err != nil {
			t.Fatalf("marshal legacy keywords: %v", err)
		}
		var decoded KeywordList
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatalf("decode legacy keywords %s: %v", data, err)
		}
		if len(decoded) != len(legacy) {
			t.Fatalf("legacy keywords %s decoded to %d entries, want %d", data, len(decoded), len(legacy))
		}
		for j := range decoded {
			if decoded[j].Text != legacy[j] || decoded[j].Source != "" {
				t.Fatalf("legacy keyword %q decoded as %+v", legacy[j], decoded[j])
			}
		}
	}

	var objects KeywordList
	objectJSON := []byte(`[{"text":"Claude","source":"ns"},{"text":"Codex","source":"ld"}]`)
	if err := json.Unmarshal(objectJSON, &objects); err != nil {
		t.Fatalf("decode object keywords: %v", err)
	}
	if len(objects) != 2 || objects[0].Source != "ns" || objects[1].Text != "Codex" {
		t.Fatalf("object keyword form decoded as %+v", objects)
	}
}

// TestHistoricalFeedFallbackProperties pins the legacy single-URL fallback and
// its precedence over rss.feeds (efd531a, preserved by 524a00b).
func TestHistoricalFeedFallbackProperties(t *testing.T) {
	cases := []struct {
		name    string
		feeds   []RSSFeed
		url     string
		wantIDs []string
	}{
		{name: "explicit-feeds-win", feeds: []RSSFeed{{ID: "ns", Name: "N", URL: "u1"}, {ID: "ld", Name: "L", URL: "u2"}}, url: "legacy", wantIDs: []string{"ns", "ld"}},
		{name: "legacy-url-only", url: "https://example.com/rss.xml", wantIDs: []string{"ns"}},
		{name: "nothing-configured", wantIDs: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cfg Config
			cfg.RSS.Feeds = tc.feeds
			cfg.RSS.URL = tc.url
			withTestConfig(t, cfg)

			feeds := getFeeds()
			var gotIDs []string
			for _, f := range feeds {
				gotIDs = append(gotIDs, f.ID)
			}
			if strings.Join(gotIDs, ",") != strings.Join(tc.wantIDs, ",") {
				t.Fatalf("getFeeds IDs = %v, want %v", gotIDs, tc.wantIDs)
			}
			if len(tc.feeds) > 0 {
				if feeds[0].Name != tc.feeds[0].Name || feeds[0].URL != tc.feeds[0].URL {
					t.Fatalf("getFeeds returned %+v, want a copy of %+v", feeds[0], tc.feeds[0])
				}
				feeds[0].Name = "mutated"
				if getFeeds()[0].Name != tc.feeds[0].Name {
					t.Fatal("getFeeds must return a defensive copy of rss.feeds")
				}
			}
			if tc.url != "" && len(tc.feeds) == 0 && len(feeds) == 1 {
				if feeds[0].Name != "NodeSeek" || feeds[0].URL != tc.url {
					t.Fatalf("legacy synthesis = %+v, want NodeSeek @ %q", feeds[0], tc.url)
				}
			}
		})
	}
}

// TestHistoricalCreatorCompatibility pins dc:creator preference over creator
// (efd531a, preserved by 524a00b): Linux.DO feeds use the namespaced form.
func TestHistoricalCreatorCompatibility(t *testing.T) {
	cases := []struct{ creator, dc, want string }{
		{creator: "plain", dc: "namespaced", want: "namespaced"},
		{creator: "plain", want: "plain"},
		{want: ""},
	}
	for _, tc := range cases {
		item := Item{Creator: tc.creator, DCCreator: tc.dc}
		if got := item.GetCreator(); got != tc.want {
			t.Fatalf("GetCreator(creator=%q, dc=%q) = %q, want %q", tc.creator, tc.dc, got, tc.want)
		}
	}
}

// TestHistoricalCacheExpiryProperties pins the 30-day retention documented for
// sent_cache.json: entries strictly older than 30 days are dropped on load,
// younger ones survive.
func TestHistoricalCacheExpiryProperties(t *testing.T) {
	now := time.Now()
	stale := []string{"stale-31d", "stale-90d"}
	fresh := []string{"fresh-1h", "fresh-29d"}
	entries := map[string]time.Time{
		"stale-31d": now.Add(-31 * 24 * time.Hour),
		"stale-90d": now.Add(-90 * 24 * time.Hour),
		"fresh-1h":  now.Add(-1 * time.Hour),
		"fresh-29d": now.Add(-29 * 24 * time.Hour),
	}
	data, err := json.Marshal(SentCache{Items: entries})
	if err != nil {
		t.Fatalf("marshal cache fixture: %v", err)
	}
	cachePath := filepath.Join(t.TempDir(), "sent_cache.json")
	if err := os.WriteFile(cachePath, data, 0644); err != nil {
		t.Fatalf("write cache fixture: %v", err)
	}

	withIsolatedSentCache(t)
	loadCacheFile(cachePath)

	cacheMu.RLock()
	defer cacheMu.RUnlock()
	for _, key := range stale {
		if _, ok := sentCache.Items[key]; ok {
			t.Fatalf("stale cache entry %q survived the 30-day expiry", key)
		}
	}
	for _, key := range fresh {
		if _, ok := sentCache.Items[key]; !ok {
			t.Fatalf("fresh cache entry %q was dropped", key)
		}
	}
}

// TestHistoricalEmailEnabledGateProperties pins the AND gate introduced with
// /email on|off (011a2f5) for every combination of host, recipients and the
// disabled switch. Historical counterexample: the disabled switch once had no
// effect on whether email was considered configured.
func TestHistoricalEmailEnabledGateProperties(t *testing.T) {
	for mask := 0; mask < 8; mask++ {
		var cfg Config
		if mask&1 != 0 {
			cfg.SMTP.Host = "smtp.invalid"
		}
		if mask&2 != 0 {
			cfg.Email.To = []string{"ops@example.com"}
		}
		cfg.Email.Disabled = mask&4 != 0
		withTestConfig(t, cfg)

		want := cfg.SMTP.Host != "" && len(cfg.Email.To) > 0 && !cfg.Email.Disabled
		if got := emailEnabled(); got != want {
			t.Fatalf("emailEnabled() = %v, want %v for host=%q to=%v disabled=%v",
				got, want, cfg.SMTP.Host, cfg.Email.To, cfg.Email.Disabled)
		}
	}
}

// withIsolatedSentCache replaces the process-wide cache for a test and restores
// the previous value afterwards; tests never run in parallel.
func withIsolatedSentCache(t *testing.T) {
	t.Helper()
	cacheMu.Lock()
	old := sentCache
	sentCache = SentCache{Items: map[string]time.Time{}}
	cacheMu.Unlock()
	t.Cleanup(func() {
		cacheMu.Lock()
		sentCache = old
		cacheMu.Unlock()
	})
}

// ---------------------------------------------------------------------------
// 5638b61 "fix: 提交依赖校验文件并修复 Release CI" and
// f1eaf04 "ci: 启用 -race 测试并用测试锁定发布矩阵与更新器一致"
//
// The workflow is parsed into a structural model. Hand-written YAML is used
// because the project forbids new runtime dependencies and the repository has
// no YAML library; comments are never interpreted as steps.
// ---------------------------------------------------------------------------

const historicalReleaseWorkflowPath = ".github/workflows/release.yml"

type historicalWorkflowStep struct {
	Name string
	Run  string
	Uses string
	Raw  string
}

type historicalWorkflowPlatform struct {
	GOOS   string
	GOARCH string
}

type historicalWorkflowJob struct {
	Name   string
	Needs  []string
	Steps  []historicalWorkflowStep
	Matrix []historicalWorkflowPlatform
}

type historicalWorkflow struct {
	Env  map[string]string
	Jobs map[string]*historicalWorkflowJob
}

func indentWidth(line string) int {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	return n
}

func unquoteYAMLValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return v[1 : len(v)-1]
		}
	}
	return v
}

func parseHistoricalReleaseWorkflow(content string) (*historicalWorkflow, error) {
	workflow := &historicalWorkflow{Env: map[string]string{}, Jobs: map[string]*historicalWorkflowJob{}}
	var envLines, jobLines []string
	section := ""
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if indentWidth(line) == 0 {
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			switch trimmed {
			case "env:":
				section = "env"
			case "jobs:":
				section = "jobs"
			default:
				section = ""
			}
			continue
		}
		switch section {
		case "env":
			envLines = append(envLines, line)
		case "jobs":
			jobLines = append(jobLines, line)
		}
	}
	for _, line := range envLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, value, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		workflow.Env[strings.TrimSpace(key)] = unquoteYAMLValue(value)
	}
	jobs, err := parseHistoricalWorkflowJobs(jobLines)
	if err != nil {
		return nil, err
	}
	workflow.Jobs = jobs
	return workflow, nil
}

func parseHistoricalWorkflowJobs(lines []string) (map[string]*historicalWorkflowJob, error) {
	jobs := map[string]*historicalWorkflowJob{}
	for i := 0; i < len(lines); {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || indentWidth(line) != 2 {
			i++
			continue
		}
		name := strings.TrimSuffix(trimmed, ":")
		if name == trimmed || strings.ContainsAny(name, " \t") {
			i++
			continue
		}
		end := i + 1
		for end < len(lines) {
			t := strings.TrimSpace(lines[end])
			if t == "" || strings.HasPrefix(t, "#") {
				end++
				continue
			}
			if indentWidth(lines[end]) == 2 && strings.HasSuffix(t, ":") {
				break
			}
			if indentWidth(lines[end]) < 2 {
				break
			}
			end++
		}
		jobs[name] = parseHistoricalWorkflowJob(name, lines[i+1:end])
		i = end
	}
	return jobs, nil
}

func parseHistoricalWorkflowJob(name string, body []string) *historicalWorkflowJob {
	job := &historicalWorkflowJob{Name: name}
	for idx, line := range body {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		switch {
		case indentWidth(line) == 4 && strings.HasPrefix(trimmed, "needs:"):
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "needs:"))
			if rest != "" {
				job.Needs = append(job.Needs, unquoteYAMLValue(rest))
				continue
			}
			for k := idx + 1; k < len(body); k++ {
				t := strings.TrimSpace(body[k])
				if t == "" || strings.HasPrefix(t, "#") {
					continue
				}
				if indentWidth(body[k]) <= 4 {
					break
				}
				if strings.HasPrefix(t, "- ") {
					job.Needs = append(job.Needs, unquoteYAMLValue(strings.TrimPrefix(t, "- ")))
				}
			}
		case trimmed == "steps:":
			job.Steps = parseHistoricalWorkflowSteps(body, idx)
		case trimmed == "matrix:":
			job.Matrix = parseHistoricalWorkflowMatrix(body, idx)
		}
	}
	return job
}

func parseHistoricalWorkflowSteps(body []string, stepsIdx int) []historicalWorkflowStep {
	stepsIndent := indentWidth(body[stepsIdx])
	var steps []historicalWorkflowStep
	var current *historicalWorkflowStep
	itemIndent := -1
	flush := func() {
		if current == nil {
			return
		}
		finishHistoricalWorkflowStep(current)
		steps = append(steps, *current)
		current = nil
	}
	for k := stepsIdx + 1; k < len(body); k++ {
		raw := body[k]
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			if current != nil {
				current.Raw += raw + "\n"
			}
			continue
		}
		ind := indentWidth(raw)
		if ind <= stepsIndent {
			break
		}
		if strings.HasPrefix(trimmed, "- ") {
			if itemIndent == -1 {
				itemIndent = ind
			}
			if ind == itemIndent {
				flush()
				current = &historicalWorkflowStep{Raw: raw + "\n"}
				continue
			}
		}
		if current != nil {
			current.Raw += raw + "\n"
		}
	}
	flush()
	return steps
}

func finishHistoricalWorkflowStep(step *historicalWorkflowStep) {
	lines := strings.Split(strings.TrimSuffix(step.Raw, "\n"), "\n")
	if len(lines) == 0 {
		return
	}
	itemIndent := indentWidth(lines[0])
	keyIndent := itemIndent + 2
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if i != 0 && indentWidth(line) != keyIndent {
			continue
		}
		if i == 0 && strings.HasPrefix(trimmed, "- ") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
		}
		switch {
		case strings.HasPrefix(trimmed, "name:") && step.Name == "":
			step.Name = unquoteYAMLValue(strings.TrimPrefix(trimmed, "name:"))
		case strings.HasPrefix(trimmed, "uses:") && step.Uses == "":
			step.Uses = unquoteYAMLValue(strings.TrimPrefix(trimmed, "uses:"))
		case strings.HasPrefix(trimmed, "run:") && step.Run == "":
			inline := strings.TrimSpace(strings.TrimPrefix(trimmed, "run:"))
			switch inline {
			case "|", "|-", ">", ">-":
				var block []string
				blockIndent := -1
				runIndent := indentWidth(line)
				for j := i + 1; j < len(lines); j++ {
					if strings.TrimSpace(lines[j]) == "" {
						block = append(block, "")
						continue
					}
					ind := indentWidth(lines[j])
					if ind <= runIndent {
						break
					}
					if blockIndent == -1 || ind < blockIndent {
						blockIndent = ind
					}
					block = append(block, strings.TrimRight(lines[j], " \t"))
					i = j
				}
				step.Run = dedentHistoricalBlock(block, blockIndent)
			default:
				step.Run = inline
			}
		}
	}
}

func dedentHistoricalBlock(lines []string, indent int) string {
	if indent < 0 {
		indent = 0
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			out[i] = ""
			continue
		}
		if len(line) >= indent {
			out[i] = line[indent:]
		} else {
			out[i] = strings.TrimLeft(line, " ")
		}
	}
	return strings.Join(out, "\n")
}

var historicalMatrixFieldRe = regexp.MustCompile(`(?i)\b(goos|goarch)\s*:\s*["']?([A-Za-z0-9_]+)`)

func parseHistoricalWorkflowMatrix(body []string, matrixIdx int) []historicalWorkflowPlatform {
	matrixIndent := indentWidth(body[matrixIdx])
	includeIdx, includeIndent := -1, 0
	for k := matrixIdx + 1; k < len(body); k++ {
		trimmed := strings.TrimSpace(body[k])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		ind := indentWidth(body[k])
		if ind <= matrixIndent {
			break
		}
		if trimmed == "include:" {
			includeIdx, includeIndent = k, ind
			break
		}
	}
	if includeIdx < 0 {
		return nil
	}
	var platforms []historicalWorkflowPlatform
	var current *historicalWorkflowPlatform
	entryIndent := -1
	flush := func() {
		if current != nil && current.GOOS != "" && current.GOARCH != "" {
			platforms = append(platforms, *current)
		}
		current = nil
	}
	for k := includeIdx + 1; k < len(body); k++ {
		raw := body[k]
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		ind := indentWidth(raw)
		if ind <= includeIndent {
			break
		}
		if strings.HasPrefix(trimmed, "- ") {
			if entryIndent == -1 {
				entryIndent = ind
			}
			if ind == entryIndent {
				flush()
				current = &historicalWorkflowPlatform{}
				parseHistoricalMatrixFields(strings.TrimPrefix(trimmed, "- "), current)
				continue
			}
		}
		if current != nil {
			parseHistoricalMatrixFields(trimmed, current)
		}
	}
	flush()
	return platforms
}

func parseHistoricalMatrixFields(text string, platform *historicalWorkflowPlatform) {
	for _, m := range historicalMatrixFieldRe.FindAllStringSubmatch(text, -1) {
		switch strings.ToLower(m[1]) {
		case "goos":
			platform.GOOS = m[2]
		case "goarch":
			platform.GOARCH = m[2]
		}
	}
}

func historicalWorkflowStepIndex(job *historicalWorkflowJob, name string) int {
	for i, step := range job.Steps {
		if step.Name == name {
			return i
		}
	}
	return -1
}

var historicalChecksumCountRe = regexp.MustCompile(`-ne\s+([0-9]+)`)

// validateHistoricalReleaseContract checks the load-bearing release rules:
// dependency verification before test/build, go.sum-based module cache, -race
// tests, matrix<->updater pairing, and the checksums-before-upload gate.
func validateHistoricalReleaseContract(workflow *historicalWorkflow) []string {
	var errs []string
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Sprintf(format, args...))
	}
	if got := workflow.Env["GOFLAGS"]; got != "-mod=readonly" {
		add("workflow env GOFLAGS = %q, want -mod=readonly", got)
	}

	const dependencyStep = "Download and verify dependencies"
	for _, requirement := range []struct{ job, next string }{
		{"test", "Test"},
		{"build", "Build"},
	} {
		job := workflow.Jobs[requirement.job]
		if job == nil {
			add("workflow is missing the %q job", requirement.job)
			continue
		}
		gateCount := 0
		gateIdx := -1
		for i, step := range job.Steps {
			if step.Name == dependencyStep {
				gateCount++
				if gateIdx == -1 {
					gateIdx = i
				}
			}
		}
		if gateCount != 1 {
			add("%s job must contain exactly one %q step, found %d", requirement.job, dependencyStep, gateCount)
		}
		if gateIdx >= 0 {
			gate := job.Steps[gateIdx]
			for _, command := range []string{"go mod download", "go mod verify", "git diff --exit-code -- go.mod go.sum"} {
				if !strings.Contains(gate.Run, command) {
					add("%s job dependency gate is missing %q", requirement.job, command)
				}
			}
			nextIdx := historicalWorkflowStepIndex(job, requirement.next)
			if nextIdx < 0 {
				add("%s job is missing the %q step", requirement.job, requirement.next)
			} else if gateIdx > nextIdx {
				add("%s job dependency gate must run before %q", requirement.job, requirement.next)
			}
		}
		for _, step := range job.Steps {
			if step.Name == "Set up Go" && !strings.Contains(step.Raw, "cache-dependency-path: go.sum") {
				add("%s job Set up Go must cache against go.sum", requirement.job)
			}
		}
	}

	if testJob := workflow.Jobs["test"]; testJob != nil {
		if i := historicalWorkflowStepIndex(testJob, "Test"); i >= 0 && !strings.Contains(testJob.Steps[i].Run, "go test -race ./...") {
			add("test job must run go test -race ./...")
		}
		if i := historicalWorkflowStepIndex(testJob, "Vet"); i >= 0 && !strings.Contains(testJob.Steps[i].Run, "go vet ./...") {
			add("test job must run go vet ./...")
		}
	}

	buildJob := workflow.Jobs["build"]
	if buildJob == nil {
		add("workflow is missing the %q job", "build")
		return errs
	}
	if len(buildJob.Matrix) == 0 {
		add("build job has no parsed matrix entries")
	}
	supported := map[string]bool{}
	for _, p := range supportedPlatforms {
		supported[p.GOOS+"/"+p.GOARCH] = true
	}
	seen := map[string]bool{}
	for _, p := range buildJob.Matrix {
		key := p.GOOS + "/" + p.GOARCH
		if seen[key] {
			add("build matrix contains duplicate entry %s", key)
		}
		seen[key] = true
		if !supported[key] {
			add("build matrix contains %s, which the updater does not support", key)
		}
		name, err := assetNameFor(p.GOOS, p.GOARCH)
		if err != nil {
			add("build matrix contains %s: %v", key, err)
			continue
		}
		ext := ""
		if p.GOOS == "windows" {
			ext = ".exe"
		}
		if want := appName + "-" + p.GOOS + "-" + p.GOARCH + ext; name != want {
			add("asset name for %s = %q, want %q", key, name, want)
		}
	}
	for key := range supported {
		if !seen[key] {
			add("build matrix is missing %s, which the updater supports", key)
		}
	}

	buildIdx := historicalWorkflowStepIndex(buildJob, "Build")
	if buildIdx < 0 {
		add("build job is missing the Build step")
	} else {
		build := buildJob.Steps[buildIdx]
		pattern := fmt.Sprintf(`name="%s-${GOOS}-${GOARCH}${ext}"`, appName)
		if !strings.Contains(build.Run, pattern) {
			add("build step must name assets %q", pattern)
		}
		if !strings.Contains(build.Run, `if [ "$GOOS" = "windows" ]`) || !strings.Contains(build.Run, `ext=".exe"`) {
			add("build step must append .exe for windows")
		}
		for _, flag := range []string{"-X main.version=${TAG}", "-X main.commit=${commit}", "-X main.buildTime=${build_time}"} {
			if !strings.Contains(build.Run, flag) {
				add("build step is missing ldflags %q", flag)
			}
		}
		if !strings.Contains(build.Raw, `CGO_ENABLED: "0"`) {
			add("build step must build with CGO_ENABLED: \"0\"")
		}
	}
	if i := historicalWorkflowStepIndex(buildJob, "Upload build artifact"); i < 0 {
		add("build job is missing the Upload build artifact step")
	} else if !strings.Contains(buildJob.Steps[i].Raw, "nodeseek-rss-monitor-${{ matrix.goos }}-${{ matrix.goarch }}") {
		add("artifact name must pair with the matrix goos/goarch")
	}

	publishJob := workflow.Jobs["publish"]
	if publishJob == nil {
		add("workflow is missing the %q job", "publish")
		return errs
	}
	needsBuild := false
	for _, need := range publishJob.Needs {
		if need == "build" {
			needsBuild = true
		}
	}
	if !needsBuild {
		add("publish job must need the build job")
	}
	generateIdx := historicalWorkflowStepIndex(publishJob, "Generate checksums.txt")
	uploadIdx := historicalWorkflowStepIndex(publishJob, "Upload assets to the existing release")
	if generateIdx < 0 {
		add("publish job is missing the Generate checksums.txt step")
	} else {
		run := publishJob.Steps[generateIdx].Run
		if !strings.Contains(run, "sha256sum") {
			add("checksums step must run sha256sum")
		}
		if !strings.Contains(run, checksumsAssetName) {
			add("checksums step must write %s", checksumsAssetName)
		}
		if m := historicalChecksumCountRe.FindStringSubmatch(run); m == nil {
			add("checksums step is missing the expected-binary count gate")
		} else if n, err := strconv.Atoi(m[1]); err != nil || n != len(buildJob.Matrix) {
			add("checksums step expects %s binaries, matrix builds %d", m[1], len(buildJob.Matrix))
		}
	}
	if uploadIdx < 0 {
		add("publish job is missing the Upload assets to the existing release step")
	} else {
		run := publishJob.Steps[uploadIdx].Run
		if !strings.Contains(run, "gh release upload") {
			add("upload step must use gh release upload")
		}
		if !strings.Contains(run, "dist/*") {
			add("upload step must upload dist/* so %s is published", checksumsAssetName)
		}
	}
	if generateIdx >= 0 && uploadIdx >= 0 && generateIdx > uploadIdx {
		add("checksums must be generated before assets are uploaded")
	}
	return errs
}

// TestHistoricalReleaseWorkflowContract verifies the real workflow against the
// 5638b61 dependency gates and the f1eaf04 matrix/updater lock.
func TestHistoricalReleaseWorkflowContract(t *testing.T) {
	content, err := os.ReadFile(historicalReleaseWorkflowPath)
	if err != nil {
		t.Fatalf("read %s: %v", historicalReleaseWorkflowPath, err)
	}
	workflow, err := parseHistoricalReleaseWorkflow(string(content))
	if err != nil {
		t.Fatalf("parse %s: %v", historicalReleaseWorkflowPath, err)
	}
	if errs := validateHistoricalReleaseContract(workflow); len(errs) != 0 {
		t.Fatalf("%s violates the historical release contract:\n%s",
			historicalReleaseWorkflowPath, strings.Join(errs, "\n"))
	}
}

// TestHistoricalReleaseDependencyFiles pins 5638b61: go.sum must be committed
// and not gitignored, otherwise the CI dependency gate cannot verify anything.
func TestHistoricalReleaseDependencyFiles(t *testing.T) {
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatalf("go.sum must be committed (5638b61): %v", err)
	}
	for _, module := range []string{"gopkg.in/gomail.v2", "github.com/robfig/cron/v3"} {
		if !bytes.Contains(sums, []byte(module)) {
			t.Fatalf("go.sum is missing %s (5638b61)", module)
		}
	}
	ignore, err := os.ReadFile(".gitignore")
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	for _, line := range strings.Split(string(ignore), "\n") {
		entry := strings.TrimSpace(line)
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		if strings.TrimPrefix(entry, "/") == "go.sum" {
			t.Fatal(".gitignore must not ignore go.sum (5638b61)")
		}
	}
}

// TestHistoricalReleaseWorkflowMutations proves the validator is load-bearing:
// each structural variant removes or breaks one historical gate and must be
// rejected. Text variants are re-parsed from the mutated workflow text, so the
// parser (not a substring search over comments) has to see the change.
func TestHistoricalReleaseWorkflowMutations(t *testing.T) {
	original, err := os.ReadFile(historicalReleaseWorkflowPath)
	if err != nil {
		t.Fatalf("read %s: %v", historicalReleaseWorkflowPath, err)
	}
	base, err := parseHistoricalReleaseWorkflow(string(original))
	if err != nil {
		t.Fatalf("parse %s: %v", historicalReleaseWorkflowPath, err)
	}
	stepRaw := func(t *testing.T, jobName, stepName string) string {
		t.Helper()
		job := base.Jobs[jobName]
		if job == nil {
			t.Fatalf("base workflow is missing job %q", jobName)
		}
		i := historicalWorkflowStepIndex(job, stepName)
		if i < 0 {
			t.Fatalf("base workflow is missing step %q in job %q", stepName, jobName)
		}
		return job.Steps[i].Raw
	}
	const dependencyStep = "Download and verify dependencies"

	cases := []struct {
		name        string
		mutateText  func(t *testing.T, content string) string
		mutateModel func(t *testing.T, workflow *historicalWorkflow)
		want        string
	}{
		{
			name: "test-dependency-gate-removed",
			mutateText: func(t *testing.T, content string) string {
				return strings.Replace(content, stepRaw(t, "test", dependencyStep), "", 1)
			},
			want: "missing",
		},
		{
			name: "build-dependency-gate-removed",
			mutateText: func(t *testing.T, content string) string {
				return strings.Replace(content, stepRaw(t, "build", dependencyStep), "", 1)
			},
			want: "missing",
		},
		{
			name: "dependency-gate-after-test",
			mutateText: func(t *testing.T, content string) string {
				gate := stepRaw(t, "test", dependencyStep)
				testStep := stepRaw(t, "test", "Test")
				content = strings.Replace(content, gate, "", 1)
				return strings.Replace(content, testStep, testStep+gate, 1)
			},
			want: "must run before",
		},
		{
			name: "matrix-drops-updater-platform",
			mutateText: func(t *testing.T, content string) string {
				return strings.Replace(content, "          - goos: darwin\n            goarch: arm64\n", "", 1)
			},
			want: "missing",
		},
		{
			name: "matrix-duplicates-platform",
			mutateModel: func(t *testing.T, workflow *historicalWorkflow) {
				build := workflow.Jobs["build"]
				build.Matrix = append(build.Matrix, build.Matrix[0])
			},
			want: "duplicate",
		},
		{
			name: "dependency-gate-loses-verify",
			mutateModel: func(t *testing.T, workflow *historicalWorkflow) {
				job := workflow.Jobs["test"]
				i := historicalWorkflowStepIndex(job, dependencyStep)
				job.Steps[i].Run = strings.ReplaceAll(job.Steps[i].Run, "go mod verify", "true")
			},
			want: "go mod verify",
		},
		{
			name: "checksums-step-skips-hashing",
			mutateText: func(t *testing.T, content string) string {
				return strings.Replace(content, `sha256sum "${files[@]}" > checksums.txt`, "echo skipped", 1)
			},
			want: "sha256sum",
		},
		{
			name: "checksums-count-gate-wrong",
			mutateText: func(t *testing.T, content string) string {
				return strings.Replace(content, "-ne 6", "-ne 7", 1)
			},
			want: "expects",
		},
		{
			name: "upload-before-checksums",
			mutateText: func(t *testing.T, content string) string {
				generate := stepRaw(t, "publish", "Generate checksums.txt")
				upload := stepRaw(t, "publish", "Upload assets to the existing release")
				content = strings.Replace(content, generate, "", 1)
				return strings.Replace(content, upload, upload+generate, 1)
			},
			want: "checksums must be generated before",
		},
		{
			name: "asset-name-drift",
			mutateModel: func(t *testing.T, workflow *historicalWorkflow) {
				build := workflow.Jobs["build"]
				i := historicalWorkflowStepIndex(build, "Build")
				build.Steps[i].Run = strings.ReplaceAll(build.Steps[i].Run, appName, "nodeseek-other")
			},
			want: "must name assets",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workflow := base
			if tc.mutateText != nil {
				mutated := tc.mutateText(t, string(original))
				if mutated == string(original) {
					t.Fatal("mutation did not change the workflow text")
				}
				parsed, err := parseHistoricalReleaseWorkflow(mutated)
				if err != nil {
					t.Fatalf("parse mutated workflow: %v", err)
				}
				workflow = parsed
			}
			if tc.mutateModel != nil {
				parsed, err := parseHistoricalReleaseWorkflow(string(original))
				if err != nil {
					t.Fatalf("re-parse workflow: %v", err)
				}
				tc.mutateModel(t, parsed)
				workflow = parsed
			}
			errs := validateHistoricalReleaseContract(workflow)
			if len(errs) == 0 {
				t.Fatalf("mutation %q was not detected by the contract validator", tc.name)
			}
			if joined := strings.Join(errs, "\n"); !strings.Contains(joined, tc.want) {
				t.Fatalf("mutation %q produced errors %q, want substring %q", tc.name, joined, tc.want)
			}
		})
	}
}
