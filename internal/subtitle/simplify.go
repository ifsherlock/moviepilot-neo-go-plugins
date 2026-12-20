package subtitle

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

//go:embed data/t2s-char.min.json
var charDictionary []byte

//go:embed data/t2s-phrase.min.json
var phraseDictionary []byte

// Simplifier is an immutable longest-phrase dictionary, safe for concurrent use.
// Supplied dictionaries are copied; callers can safely reuse their maps.
type Simplifier struct{ root *dictionaryNode }
type dictionaryNode struct {
	next     map[rune]*dictionaryNode
	value    string
	terminal bool
}

var defaultSimplifier = sync.OnceValue(func() *Simplifier {
	chars, phrases := map[string]string{}, map[string]string{}
	if err := json.Unmarshal(charDictionary, &chars); err != nil {
		panic(fmt.Sprintf("embedded character dictionary: %v", err))
	}
	if err := json.Unmarshal(phraseDictionary, &phrases); err != nil {
		panic(fmt.Sprintf("embedded phrase dictionary: %v", err))
	}
	return NewSimplifier(chars, phrases)
})

// NewSimplifier combines character and phrase maps. Phrase entries take priority.
func NewSimplifier(chars, phrases map[string]string) *Simplifier {
	root := &dictionaryNode{next: map[rune]*dictionaryNode{}}
	add := func(key, value string) {
		if key == "" {
			return
		}
		node := root
		for _, r := range key {
			if node.next[r] == nil {
				node.next[r] = &dictionaryNode{next: map[rune]*dictionaryNode{}}
			}
			node = node.next[r]
		}
		node.terminal = true
		node.value = value
	}
	for k, v := range chars {
		add(k, v)
	}
	for k, v := range phrases {
		add(k, v)
	}
	return &Simplifier{root: root}
}

// Text simplifies plain text using the longest matching phrase at every rune.
func (s *Simplifier) Text(text string) string {
	if s == nil || s.root == nil {
		return text
	}
	runes := []rune(text)
	var out strings.Builder
	for at := 0; at < len(runes); {
		node := s.root
		end := at
		replacement := ""
		for i := at; i < len(runes); i++ {
			node = node.next[runes[i]]
			if node == nil {
				break
			}
			if node.terminal {
				end = i + 1
				replacement = node.value
			}
		}
		if end > at {
			out.WriteString(replacement)
			at = end
		} else {
			out.WriteRune(runes[at])
			at++
		}
	}
	return out.String()
}

// SimplifyText applies the bundled Tongwen dictionaries (license in data/LICENSE).
func SimplifyText(text string) string { return defaultSimplifier().Text(text) }

// Simplify clones the document and changes dialogue only, preserving styles,
// font names, cue settings and ASS override blocks.
func (d Document) Simplify() Document {
	out := cloneDocument(d)
	for i := range out.Cues {
		out.Cues[i].Text = mapDialogue(out.Cues[i].Text, SimplifyText)
	}
	return out
}
