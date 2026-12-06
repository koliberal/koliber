package mobiread

import (
	"fmt"
	"strings"

	"golang.org/x/net/html"
)

// walk visits every element under n in document order. Returning false
// skips the element's children.
func walk(n *html.Node, fn func(*html.Node) bool) {
	if n.Type == html.ElementNode && !fn(n) {
		return
	}
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		walk(c, fn)
		c = next
	}
}

// rewrite gives every element of part k its final id and hands it to fn.
// An anchor this package inserted takes the id it was given; an id the book
// had is made unique across the book by naming its part.
func rewrite(doc *html.Node, k int, fn func(*html.Node)) {
	walk(doc, func(n *html.Node) bool {
		if id, ok := takeAttr(n, anchorAttr); ok {
			setAttr(n, "id", id)
		} else if id := attr(n, "id"); id != "" {
			setAttr(n, "id", partID(k, id))
		}
		// The old name attribute is an id by another name, and only
		// confuses a reader of the markup.
		if name, ok := takeAttr(n, "name"); ok && n.Data == "a" && attr(n, "id") == "" {
			setAttr(n, "id", partID(k, name))
		}
		fn(n)
		return true
	})
}

// partID is the book-wide id of an id the book's file k gave.
func partID(k int, id string) string {
	return fmt.Sprintf("p%d-%s", k, id)
}

// finishLinks keeps the links whose target is in the book and drops the
// href of the rest, counting them. Links out of the book are kept as they
// are; anything else is not a place a reader can go.
func finishLinks(book *Book) { FinishLinks(book) }

// FinishLinks is finishLinks for another reader of finished books: one that
// fills a Book from a different container, under the same promises about
// its ids and links.
func FinishLinks(book *Book) {
	ids := map[string]bool{}
	for _, p := range book.Parts {
		walk(p.Doc, func(n *html.Node) bool {
			if id := attr(n, "id"); id != "" {
				ids[id] = true
			}
			return true
		})
	}
	for _, p := range book.Parts {
		walk(p.Doc, func(n *html.Node) bool {
			href, ok := n2href(n)
			if !ok {
				return true
			}
			switch {
			case strings.HasPrefix(href, "#") && ids[href[1:]]:
			case isExternal(href):
			default:
				removeAttr(n, "href")
				book.Report.UnresolvedLinks++
			}
			return true
		})
	}
	for i := range book.TOC {
		if !ids[book.TOC[i].Target] {
			book.TOC[i].Target = ""
		}
	}
	for i := range book.Guide {
		if !ids[book.Guide[i].Target] {
			book.Guide[i].Target = ""
		}
	}
}

func n2href(n *html.Node) (string, bool) {
	if n.Data != "a" && n.Data != "area" {
		return "", false
	}
	for _, a := range n.Attr {
		if a.Key == "href" {
			return strings.TrimSpace(a.Val), true
		}
	}
	return "", false
}

func isExternal(href string) bool {
	lower := strings.ToLower(href)
	for _, scheme := range []string{"http://", "https://", "mailto:", "ftp://"} {
		if strings.HasPrefix(lower, scheme) {
			return true
		}
	}
	return false
}

// removeElements deletes every element with one of the names.
func removeElements(doc *html.Node, names ...string) {
	var doomed []*html.Node
	walk(doc, func(n *html.Node) bool {
		for _, name := range names {
			if n.Data == name {
				doomed = append(doomed, n)
				return false
			}
		}
		return true
	})
	for _, n := range doomed {
		if n.Parent != nil {
			n.Parent.RemoveChild(n)
		}
	}
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func setAttr(n *html.Node, key, val string) {
	for i := range n.Attr {
		if n.Attr[i].Key == key {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: val})
}

func takeAttr(n *html.Node, key string) (string, bool) {
	for i, a := range n.Attr {
		if a.Key == key {
			n.Attr = append(n.Attr[:i], n.Attr[i+1:]...)
			return a.Val, true
		}
	}
	return "", false
}

func removeAttr(n *html.Node, key string) { takeAttr(n, key) }
