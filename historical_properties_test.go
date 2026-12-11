package main

// Property tests for bugs that are provably fixed in the visible history and
// still carry a behavior contract today. Each section names its commit and the
// historical counterexample it encodes; see docs/bug-properties.md.

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------
// 6076927 "fix: 匹配规则"
// ---------------------------------------------------------------------------

var historicalKeywordVocabulary = []string{"claude", "code", "vps", "搬瓦工", "优惠", "德鸡", "绿云"}

// historicalKeywordCounterexamples are inputs the pre-6076927 matcher rejected.
var historicalKeywordCounterexamples = [][3]string{
	{"claude code", "", "Claude Code"},
	{"Claude  Code", "", "Claude Code"},
	{"Code Claude", "", "Claude Code"},
	{"Claude", "Code", "Claude Code"},
	{"claude code", "", "  Claude    Code  "},
	{"【优惠】搬瓦工", "", "搬瓦工 优惠"},
	{"CLAUDE CODE", "", "claude code"},
}

func oldMatcherMatch(title, description, keyword string) bool {
	return strings.Contains(title, keyword) || strings.Contains(description, keyword)
}

// TestHistoricalKeywordMatcherCounterexamples asserts the old algorithm failed
// on every seed used by FuzzHistoricalKeywordMatcher.
func TestHistoricalKeywordMatcherCounterexamples(t *testing.T) {
	for _, seed := range historicalKeywordCounterexamples {
		if oldMatcherMatch(seed[0], seed[1], seed[2]) {
			t.Fatalf("pre-6076927 matcher unexpectedly matched %q", seed)
		}
	}
}

// FuzzHistoricalKeywordMatcher fuzzes the 6076927 contract: every
// whitespace-separated token must appear case-insensitively, in any order,
// across title or description. The oracle shares the language-level Unicode
// lowercase normalization but uses an independent rune-window search.
func FuzzHistoricalKeywordMatcher(f *testing.F) {
	for _, seed := range historicalKeywordCounterexamples {
		f.Add(seed[0], seed[1], seed[2])
	}
	for _, seed := range [][3]string{{"codex", "", "code"}, {"claude", "", "claude code"}, {"", "", ""}} {
		f.Add(seed[0], seed[1], seed[2])
	}
	rng := rand.New(rand.NewSource(6076927))
	for i := 0; i < 12; i++ {
		a := historicalKeywordVocabulary[rng.Intn(len(historicalKeywordVocabulary))]
		b := historicalKeywordVocabulary[rng.Intn(len(historicalKeywordVocabulary))]
		sep := [3]string{" ", "  ", "\t"}[rng.Intn(3)]
		f.Add(strings.ToUpper(a)+sep+b, historicalKeywordVocabulary[rng.Intn(len(historicalKeywordVocabulary))], a+" "+b)
	}
	f.Fuzz(func(t *testing.T, title, description, keyword string) {
		if len(title)+len(description)+len(keyword) > 512 {
			t.Skip("bounded input")
		}
		if !utf8.ValidString(title) || !utf8.ValidString(description) || !utf8.ValidString(keyword) {
			t.Skip("out of the configured UTF-8 input domain")
		}
		lowerTitle, lowerDesc := strings.ToLower(title), strings.ToLower(description)
		parts := strings.Fields(strings.ToLower(keyword))
		want := len(parts) > 0
		for _, part := range parts {
			if !runeSubstring(lowerTitle, part) && !runeSubstring(lowerDesc, part) {
				want = false
			}
		}
		matched := matchKeywords(title, description, []string{keyword})
		if got := len(matched) > 0; got != want {
			t.Fatalf("matchKeywords(%q, %q, [%q]) matched=%v, want %v", title, description, keyword, got, want)
		}
		if duplicated := matchKeywords(title, description, []string{keyword, keyword}); len(duplicated) != 2*len(matched) {
			t.Fatalf("duplicate keyword multiplicity: base=%v duplicated=%v", matched, duplicated)
		}
	})
}

// runeSubstring is deliberately independent of strings.Contains: a rune-window
// comparison over two already-normalized (lowercased) strings.
func runeSubstring(haystack, needle string) bool {
	h, n := []rune(haystack), []rune(needle)
	if len(n) == 0 {
		return true
	}
	for i := 0; i+len(n) <= len(h); i++ {
		match := true
		for j := range n {
			if h[i+j] != n[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// 524a00b / efd531a compatibility surfaces
// ---------------------------------------------------------------------------

// TestHistoricalConfigCompatibility pins the formats older installs kept using
// after the multi-feed split: string keyword arrays, the single rss.url
// fallback, dc:creator preference, and the schedule descriptions.
func TestHistoricalConfigCompatibility(t *testing.T) {
	var legacy KeywordList
	if err := json.Unmarshal([]byte(`["德鸡","Claude Code"]`), &legacy); err != nil {
		t.Fatalf("decode legacy keywords: %v", err)
	}
	if len(legacy) != 2 || legacy[0].Text != "德鸡" || legacy[1].Text != "Claude Code" || legacy[0].Source != "" {
		t.Fatalf("legacy keywords decoded as %+v", legacy)
	}

	var cfg Config
	cfg.RSS.Feeds = []RSSFeed{{ID: "ns", Name: "NodeSeek", URL: "https://example.com/feeds.xml"}}
	cfg.RSS.URL = "https://example.com/legacy.xml"
	withTestConfig(t, cfg)
	if feeds := getFeeds(); len(feeds) != 1 || feeds[0].URL != cfg.RSS.Feeds[0].URL {
		t.Fatalf("feeds must win over rss.url: %+v", feeds)
	}
	cfg.RSS.Feeds = nil
	withTestConfig(t, cfg)
	if feeds := getFeeds(); len(feeds) != 1 || feeds[0].ID != "ns" || feeds[0].Name != "NodeSeek" || feeds[0].URL != cfg.RSS.URL {
		t.Fatalf("legacy URL fallback = %+v", feeds)
	}

	for _, tc := range []struct{ creator, dc, want string }{
		{"plain", "namespaced", "namespaced"}, {"plain", "", "plain"}, {"", "namespaced", "namespaced"}, {"", "", ""},
	} {
		if got := (Item{Creator: tc.creator, DCCreator: tc.dc}).GetCreator(); got != tc.want {
			t.Fatalf("GetCreator(%q, %q) = %q, want %q", tc.creator, tc.dc, got, tc.want)
		}
	}

	cfg.RSS.Cron = "*/5 * * * *"
	withTestConfig(t, cfg)
	if got := getScheduleDesc(); got != "Cron: */5 * * * *" {
		t.Fatalf("cron schedule = %q", got)
	}
	cfg.RSS.Cron = ""
	withTestConfig(t, cfg)
	if got := getScheduleDesc(); got != "未配置" {
		t.Fatalf("empty schedule = %q", got)
	}
}

// ---------------------------------------------------------------------------
// 5638b61 "fix: 提交依赖校验文件并修复 Release CI"
//
// The build matrix/asset pairing is already covered by release_workflow_test.go
// (f1eaf04). This section only extracts the jobs/steps/commands window needed
// for the dependency gates and a few targeted structural variants.
// ---------------------------------------------------------------------------

type historicalWorkflowStep struct {
	name       string
	run        string
	raw        string
	start, end int
}

func workflowIndent(line string) int {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	return n
}

func historicalWorkflowSteps(content, job string) []historicalWorkflowStep {
	header := regexp.MustCompile(`(?m)^  ` + regexp.QuoteMeta(job) + `:\n`)
	loc := header.FindStringIndex(content)
	if loc == nil {
		return nil
	}
	block := content[loc[1]:]
	if next := regexp.MustCompile(`(?m)^  [a-z][a-z0-9_-]*:\s*$`).FindStringIndex(block); next != nil {
		block = block[:next[0]]
	}
	stepsAt := strings.Index(block, "\n    steps:\n")
	if stepsAt < 0 {
		return nil
	}
	offset := loc[1] + stepsAt + len("\n    steps:\n")
	block = block[stepsAt+len("\n    steps:\n"):]
	starts := regexp.MustCompile(`(?m)^      - `).FindAllStringIndex(block, -1)
	steps := make([]historicalWorkflowStep, 0, len(starts))
	for i, start := range starts {
		end := len(block)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		step := historicalWorkflowStep{raw: block[start[0]:end], start: offset + start[0], end: offset + end}
		parseHistoricalWorkflowStep(&step)
		steps = append(steps, step)
	}
	return steps
}

func parseHistoricalWorkflowStep(step *historicalWorkflowStep) {
	lines := strings.Split(strings.TrimSuffix(step.raw, "\n"), "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if i == 0 && strings.HasPrefix(trimmed, "- ") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
		}
		if strings.HasPrefix(trimmed, "name:") && step.name == "" {
			step.name = strings.TrimSpace(strings.TrimPrefix(trimmed, "name:"))
			continue
		}
		if !strings.HasPrefix(trimmed, "run:") {
			continue
		}
		if inline := strings.TrimSpace(strings.TrimPrefix(trimmed, "run:")); inline != "|" {
			step.run = inline
			continue
		}
		var block []string
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			if workflowIndent(lines[j]) <= 8 {
				break
			}
			block = append(block, strings.TrimSpace(lines[j]))
		}
		step.run = strings.Join(block, "\n")
	}
}

func historicalDependencyGateErrors(content string) []string {
	var errs []string
	add := func(format string, args ...any) { errs = append(errs, fmt.Sprintf(format, args...)) }
	for _, requirement := range []struct{ job, next string }{{"test", "Test"}, {"build", "Build"}} {
		steps := historicalWorkflowSteps(content, requirement.job)
		gate, next := -1, -1
		for i, step := range steps {
			if step.name == "Download and verify dependencies" && gate < 0 {
				gate = i
			}
			if step.name == requirement.next && next < 0 {
				next = i
			}
		}
		if gate < 0 {
			add("%s job is missing the dependency verification gate", requirement.job)
			continue
		}
		for _, command := range []string{"go mod download", "go mod verify", "git diff --exit-code -- go.mod go.sum"} {
			if !slices.Contains(strings.Split(steps[gate].run, "\n"), command) {
				add("%s job dependency gate is missing %q", requirement.job, command)
			}
		}
		if next < 0 {
			add("%s job is missing the %s step", requirement.job, requirement.next)
		} else if gate > next {
			add("%s job dependency gate must run before %s", requirement.job, requirement.next)
		}
	}
	return errs
}

// TestHistoricalReleaseDependencyGates pins 5638b61: both jobs verify modules
// before Test/Build, and go.sum is committed instead of gitignored.
func TestHistoricalReleaseDependencyGates(t *testing.T) {
	content, err := os.ReadFile(".github/workflows/release.yml")
	if err != nil {
		t.Fatalf("read release workflow: %v", err)
	}
	if errs := historicalDependencyGateErrors(string(content)); len(errs) != 0 {
		t.Fatalf("release workflow violates 5638b61:\n%s", strings.Join(errs, "\n"))
	}
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatalf("go.sum must be committed (5638b61): %v", err)
	}
	if !strings.Contains(string(sums), "gopkg.in/gomail.v2") {
		t.Fatal("go.sum is missing gomail (5638b61)")
	}
	ignore, err := os.ReadFile(".gitignore")
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	for _, line := range strings.Split(string(ignore), "\n") {
		entry := strings.TrimSpace(line)
		if entry != "" && !strings.HasPrefix(entry, "#") && strings.TrimPrefix(entry, "/") == "go.sum" {
			t.Fatal(".gitignore must not ignore go.sum (5638b61)")
		}
	}
}

// TestHistoricalReleaseGateMutations proves the gate checks are load-bearing:
// removing, reordering or weakening a gate in the real workflow text must be
// detected by the same small extractor.
func TestHistoricalReleaseGateMutations(t *testing.T) {
	content, err := os.ReadFile(".github/workflows/release.yml")
	if err != nil {
		t.Fatalf("read release workflow: %v", err)
	}
	original := string(content)
	findStep := func(job, name string) historicalWorkflowStep {
		t.Helper()
		for _, step := range historicalWorkflowSteps(original, job) {
			if step.name == name {
				return step
			}
		}
		t.Fatalf("workflow is missing step %q in job %q", name, job)
		return historicalWorkflowStep{}
	}
	testGate := findStep("test", "Download and verify dependencies")
	testStep := findStep("test", "Test")
	buildGate := findStep("build", "Download and verify dependencies")

	cases := []struct {
		name   string
		want   string
		mutate func(string) string
	}{
		{"test-gate-removed", "test job is missing", func(c string) string {
			return c[:testGate.start] + c[testGate.end:]
		}},
		{"build-gate-removed", "build job is missing", func(c string) string {
			return c[:buildGate.start] + c[buildGate.end:]
		}},
		{"test-gate-after-test", "must run before", func(c string) string {
			return c[:testGate.start] + c[testGate.end:testStep.end] + testGate.raw + c[testStep.end:]
		}},
		{"gate-loses-verify", "go mod verify", func(c string) string {
			commented := strings.Replace(testGate.raw, "go mod verify", "# go mod verify", 1)
			return c[:testGate.start] + commented + c[testGate.end:]
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mutated := tc.mutate(original)
			if mutated == original {
				t.Fatal("mutation did not change the workflow text")
			}
			errs := historicalDependencyGateErrors(mutated)
			if len(errs) == 0 {
				t.Fatalf("mutation %q was not detected", tc.name)
			}
			if joined := strings.Join(errs, "\n"); !strings.Contains(joined, tc.want) {
				t.Fatalf("mutation %q errors = %q, want %q", tc.name, joined, tc.want)
			}
		})
	}
}
