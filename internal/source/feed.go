package source

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	nsAtom = "http://www.w3.org/2005/Atom"
	nsRSS1 = "http://purl.org/rss/1.0/"
	nsDC   = "http://purl.org/dc/elements/1.1/"
)

// feedItem is one entry of an RSS or Atom feed.
type feedItem struct {
	Title     string
	Link      string
	Summary   string // HTML stripped
	Published time.Time
}

// parseFeed reads an RSS 2.0, RSS 1.0 (RDF) or Atom document. Elements of
// other namespaces (media:, content:...) are ignored, except dc:date as a
// date.
func parseFeed(data []byte) ([]feedItem, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = charsetReader
	var items []feedItem
	sawFeed := false
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return items, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch {
		case se.Name.Local == "rss" || se.Name.Local == "RDF" || (se.Name.Local == "feed" && se.Name.Space == nsAtom):
			sawFeed = true
		case se.Name.Local == "item" && (se.Name.Space == "" || se.Name.Space == nsRSS1):
			it, err := readItem(d, se, false)
			if err != nil {
				return items, err
			}
			items = append(items, it)
		case se.Name.Local == "entry" && se.Name.Space == nsAtom:
			it, err := readItem(d, se, true)
			if err != nil {
				return items, err
			}
			items = append(items, it)
		}
	}
	if !sawFeed {
		return nil, errors.New("not an RSS or Atom feed")
	}
	return items, nil
}

// readItem reads the children of an item (RSS) or entry (Atom).
func readItem(d *xml.Decoder, start xml.StartElement, atom bool) (feedItem, error) {
	var it feedItem
	var updated time.Time
	for {
		tok, err := d.Token()
		if err != nil {
			return it, err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			if t.Name.Local == start.Name.Local {
				if it.Published.IsZero() {
					it.Published = updated
				}
				return it, nil
			}
		case xml.StartElement:
			own := t.Name.Space == "" || t.Name.Space == nsRSS1
			if atom {
				own = t.Name.Space == nsAtom
			}
			if atom && own && t.Name.Local == "link" {
				rel := attr(t, "rel")
				if (rel == "" || rel == "alternate") && it.Link == "" {
					it.Link = strings.TrimSpace(attr(t, "href"))
				}
				if err := d.Skip(); err != nil {
					return it, err
				}
				continue
			}
			text, err := readText(d)
			if err != nil {
				return it, err
			}
			switch {
			case own && t.Name.Local == "title":
				it.Title = cleanText(text)
			case own && !atom && t.Name.Local == "link":
				if it.Link == "" {
					it.Link = strings.TrimSpace(text)
				}
			case own && !atom && t.Name.Local == "guid" && attr(t, "isPermaLink") != "false":
				if it.Link == "" && strings.HasPrefix(strings.TrimSpace(text), "http") {
					it.Link = strings.TrimSpace(text)
				}
			case own && (t.Name.Local == "description" || t.Name.Local == "summary"):
				it.Summary = cleanText(text)
			case own && atom && t.Name.Local == "content":
				if it.Summary == "" {
					it.Summary = cleanText(text)
				}
			case own && (t.Name.Local == "pubDate" || t.Name.Local == "published"):
				it.Published = parseDate(text)
			case own && t.Name.Local == "updated", t.Name.Space == nsDC && t.Name.Local == "date":
				if updated.IsZero() {
					updated = parseDate(text)
				}
			}
		}
	}
}

// readText returns the text inside the element just opened, nested elements
// included, and consumes its end.
func readText(d *xml.Decoder) (string, error) {
	var b strings.Builder
	depth := 1
	for depth > 0 {
		tok, err := d.Token()
		if err != nil {
			return b.String(), err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			b.WriteByte(' ')
		case xml.EndElement:
			depth--
			b.WriteByte(' ')
		case xml.CharData:
			b.Write(t)
		}
	}
	return b.String(), nil
}

func attr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

var dateLayouts = []string{
	time.RFC1123Z, time.RFC1123, time.RFC3339, time.RFC3339Nano,
	"Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", "Mon, 2 Jan 2006 15:04:05 Z07:00",
	"Mon, 02 Jan 2006 15:04 -0700", "Mon, 2 Jan 2006 15:04 -0700",
	"2 Jan 2006 15:04:05 -0700", "02 Jan 2006 15:04:05 -0700",
	"Mon, 02 Jan 2006 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04:05",
	"2006-01-02T15:04:05-07:00", "2006-01-02",
}

// parseDate reads the date formats feeds use; zero when none fits.
func parseDate(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// charsetReader decodes the single-byte charsets feeds still use.
func charsetReader(charset string, in io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "utf-8", "utf8", "us-ascii", "ascii":
		return in, nil
	case "iso-8859-1", "latin1", "iso-8859-15", "windows-1252", "cp1252":
		b, err := io.ReadAll(in)
		if err != nil {
			return nil, err
		}
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
			if c >= 0x80 && c < 0xa0 {
				if x := cp1252[c-0x80]; x != 0 {
					r[i] = x
				}
			}
		}
		return strings.NewReader(string(r)), nil
	}
	return nil, fmt.Errorf("unsupported charset %q", charset)
}

// cp1252 maps the bytes 0x80-0x9f of Windows-1252.
var cp1252 = [32]rune{
	'€', 0, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', 0, 'Ž', 0,
	0, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', 0, 'ž', 'Ÿ',
}
