package epubread

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
)

// Namespaces whose attributes keep their prefix, as the converter reads
// them: epub:type, xml:lang.
const (
	nsXHTML = "http://www.w3.org/1999/xhtml"
	nsEPUB  = "http://www.idpf.org/2007/ops"
	nsXML   = "http://www.w3.org/XML/1998/namespace"
	nsXLink = "http://www.w3.org/1999/xlink"
)

// parseDocument reads a content document into the tree the converter walks.
//
// An EPUB's documents are XHTML, and they are read as the XML they are: an
// HTML parser takes <a id="x"/> for an opening tag and <title/> for the
// start of a title that never ends, and the text after either is lost or
// misplaced. A file that is not well-formed XML, which a book made by hand
// can be, is read as HTML instead, the way a browser shows it.
func parseDocument(data []byte) (*html.Node, error) {
	if doc, err := parseXHTML(data); err == nil && find(doc, atom.Body) != nil {
		return doc, nil
	}
	r, err := charset.NewReader(bytes.NewReader(data), "")
	if err != nil {
		r = bytes.NewReader(data)
	}
	return html.Parse(r)
}

func parseXHTML(data []byte) (*html.Node, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Entity = xml.HTMLEntity
	d.CharsetReader = charsetReader

	root := &html.Node{Type: html.DocumentNode}
	cur := root
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := t.Name.Local
			if t.Name.Space == nsXHTML || t.Name.Space == "" {
				name = strings.ToLower(name)
			}
			n := &html.Node{Type: html.ElementNode, Data: name, DataAtom: atom.Lookup([]byte(name))}
			for _, a := range t.Attr {
				key := ""
				switch {
				case a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns"):
					continue
				case a.Name.Space == nsEPUB:
					key = "epub:" + a.Name.Local
				case a.Name.Space == nsXML || a.Name.Space == "xml":
					key = "xml:" + a.Name.Local
				case a.Name.Space == nsXLink:
					key = "xlink:" + a.Name.Local
				default:
					key = strings.ToLower(a.Name.Local)
				}
				n.Attr = append(n.Attr, html.Attribute{Key: key, Val: a.Value})
			}
			// The language of an XHTML element is its xml:lang; HTML reads
			// lang, and the converter with it.
			if v := attr(n, "xml:lang"); v != "" && attr(n, "lang") == "" {
				n.Attr = append(n.Attr, html.Attribute{Key: "lang", Val: v})
			}
			cur.AppendChild(n)
			cur = n
		case xml.EndElement:
			if cur.Parent != nil {
				cur = cur.Parent
			}
		case xml.CharData:
			if cur == root {
				continue
			}
			cur.AppendChild(&html.Node{Type: html.TextNode, Data: string(t)})
		}
	}
	return root, nil
}

// charsetReader reads a file written in an encoding other than UTF-8.
func charsetReader(label string, input io.Reader) (io.Reader, error) {
	return charset.NewReaderLabel(label, input)
}

// decodeText is a style sheet's text.
func decodeText(b []byte) string {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}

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

// find is the first element of the kind under n.
func find(n *html.Node, a atom.Atom) *html.Node {
	var found *html.Node
	var visit func(*html.Node)
	visit = func(x *html.Node) {
		if found != nil {
			return
		}
		if x.Type == html.ElementNode && x.DataAtom == a {
			found = x
			return
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(n)
	return found
}

// child is the first child element of the kind.
func child(n *html.Node, a atom.Atom) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.DataAtom == a {
			return c
		}
	}
	return nil
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var visit func(*html.Node)
	visit = func(x *html.Node) {
		if x.Type == html.TextNode {
			b.WriteString(x.Data)
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(n)
	return b.String()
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
	for i, a := range n.Attr {
		if a.Key == key {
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

// hasToken reports whether a space-separated attribute value holds a word.
func hasToken(value, word string) bool {
	for _, w := range strings.Fields(value) {
		if strings.EqualFold(w, word) {
			return true
		}
	}
	return false
}
