package online

import (
	"html"
	"strings"
	"unicode"
)

// This bounded scanner reads static HTML only. It never executes JavaScript,
// fetches resources, or infers links that the source page did not supply.
type htmlNode struct {
	tag      string
	attrs    map[string]string
	text     string
	children []*htmlNode
}

func parseHTML(input string) (*htmlNode, error) {
	root := &htmlNode{tag: "document"}
	stack := []*htmlNode{root}
	nodes := 0
	for len(input) > 0 {
		top := stack[len(stack)-1]
		if input[0] != '<' {
			end := strings.IndexByte(input, '<')
			if end < 0 {
				end = len(input)
			}
			top.children = append(top.children, &htmlNode{text: html.UnescapeString(input[:end])})
			input = input[end:]
			continue
		}
		if strings.HasPrefix(input, "<!--") {
			end := strings.Index(input, "-->")
			if end < 0 {
				return nil, ErrProtocol
			}
			input = input[end+3:]
			continue
		}
		end, quote := 1, byte(0)
		for ; end < len(input); end++ {
			ch := input[end]
			if quote != 0 {
				if ch == quote {
					quote = 0
				}
				continue
			}
			if ch == '"' || ch == '\'' {
				quote = ch
				continue
			}
			if ch == '>' {
				break
			}
		}
		if end == len(input) {
			return nil, ErrProtocol
		}
		raw := strings.TrimSpace(input[1:end])
		input = input[end+1:]
		if raw == "" || raw[0] == '!' || raw[0] == '?' {
			continue
		}
		if raw[0] == '/' {
			tag := strings.ToLower(strings.TrimSpace(raw[1:]))
			for i := len(stack) - 1; i > 0; i-- {
				if stack[i].tag == tag {
					stack = stack[:i]
					break
				}
			}
			continue
		}
		tag, attrs, err := parseTag(raw)
		if err != nil {
			return nil, err
		}
		// HTML permits omitted cell/row closing tags.
		if tag == "td" || tag == "th" || tag == "tr" {
			for i := len(stack) - 1; i > 0; i-- {
				prior := stack[i].tag
				if prior == "table" || prior == "tbody" {
					break
				}
				if (tag == "tr" && prior == "tr") || ((tag == "td" || tag == "th") && (prior == "td" || prior == "th")) {
					stack = stack[:i]
					break
				}
			}
		}
		node := &htmlNode{tag: tag, attrs: attrs}
		top = stack[len(stack)-1]
		top.children = append(top.children, node)
		nodes++
		if nodes > 65536 || len(stack) > 128 {
			return nil, ErrProtocol
		}
		if tag == "script" || tag == "style" {
			marker := "</" + tag
			end := strings.Index(strings.ToLower(input), marker)
			if end < 0 {
				return nil, ErrProtocol
			}
			input = input[end:]
			continue
		}
		if strings.HasSuffix(raw, "/") || voidTag(tag) {
			continue
		}
		stack = append(stack, node)
	}
	return root, nil
}

func parseTag(raw string) (string, map[string]string, error) {
	end := 0
	for end < len(raw) && !unicode.IsSpace(rune(raw[end])) && raw[end] != '/' {
		end++
	}
	if end == 0 {
		return "", nil, ErrProtocol
	}
	tag := strings.ToLower(raw[:end])
	raw = raw[end:]
	attrs := make(map[string]string)
	for {
		raw = strings.TrimSpace(raw)
		if raw == "" || raw == "/" {
			break
		}
		end = 0
		for end < len(raw) && !unicode.IsSpace(rune(raw[end])) && raw[end] != '=' && raw[end] != '/' {
			end++
		}
		if end == 0 {
			return "", nil, ErrProtocol
		}
		key := strings.ToLower(raw[:end])
		raw = strings.TrimSpace(raw[end:])
		value := ""
		if strings.HasPrefix(raw, "=") {
			raw = strings.TrimSpace(raw[1:])
			if raw == "" {
				return "", nil, ErrProtocol
			}
			if raw[0] == '"' || raw[0] == '\'' {
				quote := raw[0]
				end = strings.IndexByte(raw[1:], quote)
				if end < 0 {
					return "", nil, ErrProtocol
				}
				value = raw[1 : end+1]
				raw = raw[end+2:]
			} else {
				end = 0
				for end < len(raw) && !unicode.IsSpace(rune(raw[end])) {
					end++
				}
				value = raw[:end]
				raw = raw[end:]
			}
		}
		attrs[key] = html.UnescapeString(value)
	}
	return tag, attrs, nil
}

func voidTag(tag string) bool {
	switch tag {
	case "area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr":
		return true
	}
	return false
}

func (n *htmlNode) content() string {
	var out strings.Builder
	var visit func(*htmlNode)
	visit = func(node *htmlNode) {
		out.WriteString(node.text)
		for _, child := range node.children {
			visit(child)
		}
	}
	visit(n)
	return strings.Join(strings.Fields(out.String()), " ")
}

func (n *htmlNode) find(tag string) []*htmlNode {
	var out []*htmlNode
	var visit func(*htmlNode)
	visit = func(node *htmlNode) {
		if node.tag == tag {
			out = append(out, node)
		}
		for _, child := range node.children {
			visit(child)
		}
	}
	visit(n)
	return out
}

func (n *htmlNode) hasClass(class string) bool {
	for _, name := range strings.Fields(n.attrs["class"]) {
		if name == class {
			return true
		}
	}
	return false
}
