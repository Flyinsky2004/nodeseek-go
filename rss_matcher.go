package main

import "strings"

const rssIndexedKeywordThreshold = 32

type rssKeywordParts struct {
	text  string
	parts []string
}

// An rssMatcher belongs to one feed in one scan. Its index reuses a bit set
// across items, so callers must not share a matcher across concurrent scans.
type rssMatcher struct {
	keywords []rssKeywordParts
	index    *rssMatchIndex
}

func compileRSSKeywords(texts []string) []rssKeywordParts {
	keywords := make([]rssKeywordParts, 0, len(texts))
	for _, text := range texts {
		if parts := strings.Fields(strings.ToLower(text)); len(parts) != 0 {
			keywords = append(keywords, rssKeywordParts{text, parts})
		}
	}
	return keywords
}

func newRSSMatcher(texts []string) *rssMatcher {
	keywords := compileRSSKeywords(texts)
	if len(keywords) >= rssIndexedKeywordThreshold {
		return &rssMatcher{index: newRSSMatchIndex(keywords)}
	}
	return &rssMatcher{keywords: keywords}
}

func (m *rssMatcher) match(title, description string) []string {
	if len(m.keywords) == 0 && m.index == nil {
		return nil
	}
	title, description = strings.ToLower(title), strings.ToLower(description)
	if m.index != nil {
		return m.index.match(title, description)
	}
	var matched []string
	for _, keyword := range m.keywords {
		allMatch := true
		for _, part := range keyword.parts {
			if !strings.Contains(title, part) && !strings.Contains(description, part) {
				allMatch = false
				break
			}
		}
		if allMatch {
			matched = append(matched, keyword.text)
		}
	}
	return matched
}

type rssIndexedKeyword struct {
	text string
	end  int // exclusive end of this keyword's terms in keywordTerms
}

// rssMatchIndex implements a sparse Aho–Corasick trie over bytes, matching
// strings.Contains after strings.ToLower, including for malformed UTF-8.
type rssMatchIndex struct {
	root         [256]int
	nodes        []rssMatchNode
	edges        []rssMatchEdge
	keywords     []rssIndexedKeyword
	keywordTerms []int
	found        []uint64
}

type rssMatchNode struct {
	edge   int
	fail   int
	output int // nearest terminal state among the failure links, or root
	term   int // one-based term number, or zero for a nonterminal state
}

type rssMatchEdge struct {
	next int
	to   int
	char byte
}

func newRSSMatchIndex(keywords []rssKeywordParts) *rssMatchIndex {
	index := &rssMatchIndex{
		nodes:    make([]rssMatchNode, 1),
		edges:    make([]rssMatchEdge, 1),
		keywords: make([]rssIndexedKeyword, 0, len(keywords)),
	}
	termCount := 0
	for _, keyword := range keywords {
		for _, part := range keyword.parts {
			state := 0
			for i := 0; i < len(part); i++ {
				char := part[i]
				child := index.child(state, char)
				if child == 0 {
					child = len(index.nodes)
					index.nodes = append(index.nodes, rssMatchNode{})
					index.edges = append(index.edges, rssMatchEdge{index.nodes[state].edge, child, char})
					index.nodes[state].edge = len(index.edges) - 1
					if state == 0 {
						index.root[char] = child
					}
				}
				state = child
			}
			if index.nodes[state].term == 0 {
				termCount++
				index.nodes[state].term = termCount
			}
			index.keywordTerms = append(index.keywordTerms, index.nodes[state].term-1)
		}
		index.keywords = append(index.keywords, rssIndexedKeyword{keyword.text, len(index.keywordTerms)})
	}
	index.found = make([]uint64, (termCount+63)/64)

	// Visit parents before children so each failure state's output is ready.
	queue := make([]int, 0, len(index.nodes)-1)
	for edge := index.nodes[0].edge; edge != 0; edge = index.edges[edge].next {
		queue = append(queue, index.edges[edge].to)
	}
	for i := 0; i < len(queue); i++ {
		state := queue[i]
		for edge := index.nodes[state].edge; edge != 0; edge = index.edges[edge].next {
			e := index.edges[edge]
			fail := index.advance(index.nodes[state].fail, e.char)
			index.nodes[e.to].fail = fail
			index.nodes[e.to].output = index.nodes[fail].output
			if index.nodes[fail].term != 0 {
				index.nodes[e.to].output = fail
			}
			queue = append(queue, e.to)
		}
	}
	return index
}

func (m *rssMatchIndex) child(state int, char byte) int {
	if state == 0 {
		return m.root[char]
	}
	for edge := m.nodes[state].edge; edge != 0; edge = m.edges[edge].next {
		if m.edges[edge].char == char {
			return m.edges[edge].to
		}
	}
	return 0
}

func (m *rssMatchIndex) advance(state int, char byte) int {
	for {
		next := m.child(state, char)
		if next != 0 || state == 0 {
			return next
		}
		state = m.nodes[state].fail
	}
}

func (m *rssMatchIndex) findTerms(text string) bool {
	state := 0
	foundAny := false
	for i := 0; i < len(text); i++ {
		state = m.advance(state, text[i])
		if state == 0 {
			continue
		}
		out := state
		if m.nodes[out].term == 0 {
			out = m.nodes[out].output
		}
		for ; out != 0; out = m.nodes[out].output {
			term := m.nodes[out].term - 1
			mask := uint64(1) << (term % 64)
			if m.found[term/64]&mask != 0 {
				// An earlier visit already marked this term and its suffixes.
				break
			}
			m.found[term/64] |= mask
			foundAny = true
		}
	}
	return foundAny
}

func (m *rssMatchIndex) match(title, description string) []string {
	clear(m.found)
	// Start each field at the root. Only the set of found terms is shared.
	foundInTitle := m.findTerms(title)
	foundInDescription := m.findTerms(description)
	if !foundInTitle && !foundInDescription {
		return nil
	}
	var matched []string
	start := 0
	for _, keyword := range m.keywords {
		allMatch := true
		for _, term := range m.keywordTerms[start:keyword.end] {
			if m.found[term/64]&(uint64(1)<<(term%64)) == 0 {
				allMatch = false
				break
			}
		}
		if allMatch {
			matched = append(matched, keyword.text)
		}
		start = keyword.end
	}
	return matched
}
