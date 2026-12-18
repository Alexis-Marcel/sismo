package source

import (
	"strings"
	"testing"
)

func TestCanonical(t *testing.T) {
	cases := map[string]string{
		"HTTPS://Example.ORG/a/b?utm_source=x&id=3#top":   "https://example.org/a/b?id=3",
		"https://example.org:443/x?fbclid=1&gclid=2":      "https://example.org/x",
		"http://www.Example.org":                          "http://www.example.org/",
		"https://news.ycombinator.com/item?id=41539125":   "https://news.ycombinator.com/item?id=41539125",
		"https://example.org/news_view.htm?Seq_Code=2062": "https://example.org/news_view.htm?Seq_Code=2062",
		"  https://example.org/p?b=2&a=1&UTM_Medium=m ":   "https://example.org/p?b=2&a=1",
		"https://example.org/p?flag&x=%zz;y=1&fbclid=3":   "https://example.org/p?flag&x=%zz;y=1",
		"not a url": "not a url",
	}
	for in, want := range cases {
		if got := Canonical(in); got != want {
			t.Errorf("Canonical(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOutletCountry(t *testing.T) {
	cases := map[string]string{
		"lemonde.fr": "FR", "www.bbc.co.uk": "GB", "nytimes.com": "US",
		"timesofindia.indiatimes.com": "IN", "kreiszeitung.de": "DE", "elliberal.com.ar": "AR",
		"mistral.ai": "", "example.io": "", "example.com": "", "news.yam.md": "MD",
		"aljazeera.com": "QA",
	}
	for in, want := range cases {
		if got := outletCountry(in); got != want {
			t.Errorf("outletCountry(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestISO1(t *testing.T) {
	// Every source language seen in one translated GKG file.
	seen := "deu zho ita spa rus tur ron fra ell por vie pol kor jpn ukr ind bul srp ara tel slv hye sqi hrv ben hun dan mkd fin hin mar slk lit mal nld ces tha nor swe est"
	for _, c := range strings.Fields(seen) {
		if got := iso1(c); len(got) != 2 {
			t.Errorf("iso1(%q) = %q", c, got)
		}
	}
	if iso1("fra") != "fr" || iso1("zho") != "zh" || iso1("xxx") != "" {
		t.Error("iso1 maps wrongly")
	}
}

func TestFIPS(t *testing.T) {
	// FIPS codes that are another country's ISO code.
	cases := map[string]string{"AS": "AU", "AU": "AT", "CH": "CN", "GM": "DE", "SZ": "CH", "IS": "IL", "RS": "RU", "NI": "NG", "UK": "GB", "UP": "UA", "JA": "JP"}
	for f, want := range cases {
		if got := fipsToISO[f]; got != want {
			t.Errorf("fipsToISO[%q] = %q, want %q", f, got, want)
		}
	}
	for f, iso := range fipsToISO {
		if len(f) != 2 || len(iso) != 2 {
			t.Errorf("bad entry %q: %q", f, iso)
		}
	}
}

func TestStripOutlet(t *testing.T) {
	cases := []struct{ title, dom, want string }{
		{"Sunyanimanhene outlines 10-year agenda – Ghanamma.com", "ghanamma.com", "Sunyanimanhene outlines 10-year agenda"},
		{"Over half of workers rally | The Korea Times", "koreatimes.co.kr", "Over half of workers rally"},
		{"Ukraine - Russia talks resume", "example.org", "Ukraine - Russia talks resume"},
		{"Budget vote - Le Monde.fr", "lemonde.fr", "Budget vote"},
		{"Storm hits coast - BBC News", "bbc.co.uk", "Storm hits coast"},
		{"Coupe du monde : Argentine - France", "france24.com", "Coupe du monde : Argentine - France"},
		{"Climat - le monde retient son souffle", "lemonde.fr", "Climat - le monde retient son souffle"},
		{"Gaza ceasefire - a new dawn?", "dawn.com", "Gaza ceasefire - a new dawn?"},
	}
	for _, c := range cases {
		if got := stripOutlet(c.title, c.dom); got != c.want {
			t.Errorf("stripOutlet(%q, %q) = %q, want %q", c.title, c.dom, got, c.want)
		}
	}
}

func TestCleanAndTruncate(t *testing.T) {
	if got := cleanText("<p>Hello&nbsp;<b>world</b> &amp; more</p>\n\n"); got != "Hello world & more" {
		t.Errorf("cleanText = %q", got)
	}
	long := strings.Repeat("word ", 200)
	got := truncate(long, 400)
	if n := len([]rune(got)); n > 401 || !strings.HasSuffix(got, "…") {
		t.Errorf("truncate gave %d runes: %q", n, got[len(got)-10:])
	}
}
