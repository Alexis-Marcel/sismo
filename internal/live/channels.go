// Package live knows the world's public live news channels: a curated table of
// official broadcasters' free 24/7 streams on YouTube (no third-party
// restreams), a checker that finds which are live right now, and a ranking
// that picks the channels most relevant to a story (the countries it is about,
// then its outlets' countries and languages, then international channels).
//
// It answers "show me what is happening": when a story breaks, the assistant
// can open the live TV of the place.
package live

import "net/url"

// Channel is one broadcaster's live news stream.
type Channel struct {
	Key           string   // stable, unique: "france24-en"
	Name          string   // as the broadcaster names it
	Country       string   // broadcaster's country, ISO 3166-1 alpha-2
	Lang          string   // ISO 639-1
	YouTube       string   // the official YouTube channel id (UC…)
	Handle        string   // its @handle, for the watch URL
	International bool     // covers the whole world, not mostly its country
	Covers        []string // countries it covers closely besides its own
	Topic         string   // when set, it suits only stories of this topic
}

// WatchURL opens the channel's current live stream on YouTube.
func (c Channel) WatchURL() string { return "https://www.youtube.com/" + c.Handle + "/live" }

// EmbedURL is an iframe URL that plays the channel's current live stream.
func (c Channel) EmbedURL() string {
	return "https://www.youtube.com/embed/live_stream?channel=" + url.QueryEscape(c.YouTube)
}

// Regions some channels cover closely.
var (
	mena = []string{"AE", "BH", "DZ", "EG", "IL", "IQ", "IR", "JO", "KW", "LB", "LY", "MA", "OM", "PS", "QA",
		"SA", "SD", "SY", "TN", "TR", "YE"}
	africa = []string{"AO", "BF", "BJ", "CD", "CF", "CG", "CI", "CM", "DZ", "EG", "ET", "GA", "GH", "GN", "KE",
		"LY", "MA", "MG", "ML", "MZ", "NE", "NG", "RW", "SD", "SN", "SO", "SS", "TD", "TN", "TZ", "UG", "ZA", "ZM", "ZW"}
	seAsia = []string{"BN", "ID", "KH", "LA", "MM", "MY", "PH", "TH", "VN", "TL", "CN", "HK", "TW"}
	europe = []string{"AT", "BE", "BG", "CH", "CY", "CZ", "DE", "DK", "EE", "ES", "FI", "FR", "GB", "GR", "HR",
		"HU", "IE", "IT", "LT", "LU", "LV", "MT", "NL", "NO", "PL", "PT", "RO", "SE", "SI", "SK"}
	eastEurope = []string{"UA", "BY", "RU", "LT", "LV", "EE", "MD", "RO", "SK", "CZ", "HU", "GE"}
	southAsia  = []string{"PK", "BD", "LK", "NP", "AF"}
	latAm      = []string{"AR", "BO", "CL", "CO", "CU", "EC", "GT", "HN", "MX", "NI", "PA", "PE", "PY", "SV", "UY", "VE"}
)

// Channels is the table: official broadcasters only, each one's official
// YouTube channel, checked live on 2026-12-18. International channels first.
var Channels = []Channel{
	// International, by language.
	{Key: "france24-en", Name: "FRANCE 24 English", Country: "FR", Lang: "en", YouTube: "UCQfwfsi5VrQ8yKZ-UWmAEFg", Handle: "@France24_en", International: true, Covers: africa},
	{Key: "france24-fr", Name: "FRANCE 24", Country: "FR", Lang: "fr", YouTube: "UCCCPCZNChQdGa9EkATeye4g", Handle: "@France24", International: true, Covers: africa},
	{Key: "france24-ar", Name: "FRANCE 24 Arabic", Country: "FR", Lang: "ar", YouTube: "UCdTyuXgmJkG_O8_75eqej-w", Handle: "@France24_ar", International: true, Covers: mena},
	{Key: "france24-es", Name: "FRANCE 24 Español", Country: "FR", Lang: "es", YouTube: "UCUdOoVWuWmgo1wByzcsyKDQ", Handle: "@France24_es", International: true, Covers: latAm},
	{Key: "aljazeera-en", Name: "Al Jazeera English", Country: "QA", Lang: "en", YouTube: "UCNye-wNBqNL5ZzHSJj3l8Bg", Handle: "@aljazeeraenglish", International: true, Covers: mena},
	{Key: "dw-en", Name: "DW News", Country: "DE", Lang: "en", YouTube: "UCknLrEdhRCp1aegoMqRaCZg", Handle: "@dwnews", International: true, Covers: europe},
	{Key: "euronews-en", Name: "Euronews English", Country: "FR", Lang: "en", YouTube: "UCSrZ3UV4jOidv8ppoVuvW9Q", Handle: "@euronews", International: true, Covers: europe},
	{Key: "trtworld", Name: "TRT World", Country: "TR", Lang: "en", YouTube: "UC7fWeaHhqgM4Ry-RMpM2YYw", Handle: "@trtworld", International: true, Covers: mena},
	{Key: "cna", Name: "CNA", Country: "SG", Lang: "en", YouTube: "UC83jt4dlz1Gjl58fzQrrKZg", Handle: "@channelnewsasia", International: true, Covers: seAsia},
	{Key: "nhkworld", Name: "NHK WORLD-JAPAN", Country: "JP", Lang: "en", YouTube: "UCSPEjw8F2nQDtmUKPFNF7_A", Handle: "@NHKWORLDJAPAN", International: true},
	{Key: "bloomberg", Name: "Bloomberg Television", Country: "US", Lang: "en", YouTube: "UCIALMKvObZNtJ6AmdCLP7Lg", Handle: "@markets", International: true},
	{Key: "africanews-en", Name: "Africanews", Country: "CG", Lang: "en", YouTube: "UC1_E8NeF5QHY2dtdLRBCCLA", Handle: "@africanews", International: true, Covers: africa},
	{Key: "tvpworld", Name: "TVP World", Country: "PL", Lang: "en", YouTube: "UCBjUPsHj7bXt24SUWNoZ0zA", Handle: "@tvpworld", International: true, Covers: eastEurope},
	{Key: "cgtn", Name: "CGTN", Country: "CN", Lang: "en", YouTube: "UCgrNz-aDmcr2uuto8_DL2jg", Handle: "@CGTN", International: true},
	{Key: "wion", Name: "WION", Country: "IN", Lang: "en", YouTube: "UC_gUM8rL-Lrg6O3adPW9K1g", Handle: "@WION", International: true, Covers: southAsia},
	{Key: "ap", Name: "Associated Press", Country: "US", Lang: "en", YouTube: "UC52X5wxOL_s5yw0dQk7NtgA", Handle: "@AssociatedPress", International: true},

	// Arabic.
	{Key: "aljazeera-ar", Name: "Al Jazeera Arabic", Country: "QA", Lang: "ar", YouTube: "UCfiwzLy-8yKzIbsmZTzxDgw", Handle: "@aljazeera", Covers: mena},
	{Key: "alarabiya", Name: "Al Arabiya", Country: "SA", Lang: "ar", YouTube: "UCahpxixMCwoANAftn6IxkTg", Handle: "@AlArabiya", Covers: mena},
	{Key: "skynews-ar", Name: "Sky News Arabia", Country: "AE", Lang: "ar", YouTube: "UCIJXOvggjKtCagMfxvcCzAA", Handle: "@skynewsarabia", Covers: mena},
	{Key: "dw-ar", Name: "DW Arabic", Country: "DE", Lang: "ar", YouTube: "UC30ditU5JI16o5NbFsHde_Q", Handle: "@dwarabic", Covers: mena},

	// Europe.
	{Key: "franceinfo", Name: "franceinfo", Country: "FR", Lang: "fr", YouTube: "UCO6K_kkdP-lnSCiO3tPx7WA", Handle: "@franceinfo"},
	{Key: "bfmtv", Name: "BFMTV", Country: "FR", Lang: "fr", YouTube: "UCXwDLMDV86ldKoFVc_g8P0g", Handle: "@BFMTV"},
	{Key: "euronews-fr", Name: "Euronews français", Country: "FR", Lang: "fr", YouTube: "UCW2QcKZiU8aUGg4yxCIditg", Handle: "@euronewsfr", Covers: europe},
	{Key: "euronews-de", Name: "Euronews deutsch", Country: "FR", Lang: "de", YouTube: "UCACdxU3VrJIJc7ujxtHWs1w", Handle: "@euronewsde", Covers: europe},
	{Key: "euronews-es", Name: "Euronews español", Country: "FR", Lang: "es", YouTube: "UCyoGb3SMlTlB8CLGVH4c8Rw", Handle: "@euronewses", Covers: europe},
	{Key: "euronews-it", Name: "Euronews italiano", Country: "FR", Lang: "it", YouTube: "UC1mX9vuLOYf8fhaXS_KcDRg", Handle: "@euronewsit", Covers: europe},
	{Key: "euronews-pt", Name: "Euronews português", Country: "FR", Lang: "pt", YouTube: "UCUmEPYxmnyQDeRUcFkslmQw", Handle: "@euronewspt", Covers: europe},
	{Key: "dw-es", Name: "DW Español", Country: "DE", Lang: "es", YouTube: "UCT4Jg8h03dD0iN3Pb5L0PMA", Handle: "@dwespanol", Covers: latAm},
	{Key: "phoenix", Name: "phoenix", Country: "DE", Lang: "de", YouTube: "UCwyiPnNlT8UABRmGmU0T9jg", Handle: "@phoenix"},
	{Key: "skynews", Name: "Sky News", Country: "GB", Lang: "en", YouTube: "UCoMdktPbSTixAyNGwb-UYkQ", Handle: "@SkyNews"},
	{Key: "rtve", Name: "RTVE Noticias", Country: "ES", Lang: "es", YouTube: "UC7QZIf0dta-XPXsp9Hv4dTw", Handle: "@rtvenoticias"},
	{Key: "skytg24", Name: "Sky TG24", Country: "IT", Lang: "it", YouTube: "UCz6E3lF72mb6uoJ-mOlNo2A", Handle: "@SkyTG24"},
	{Key: "trthaber", Name: "TRT Haber", Country: "TR", Lang: "tr", YouTube: "UCBgTP2LOFVPmq15W-RH-WXA", Handle: "@trthaber"},

	// Americas.
	{Key: "nbcnews", Name: "NBC News NOW", Country: "US", Lang: "en", YouTube: "UCeY0bbntWzzVIaj2z3QigXg", Handle: "@NBCNews"},
	{Key: "abcnews-us", Name: "ABC News Live", Country: "US", Lang: "en", YouTube: "UCBi2mrWuNuyYy4gbM6fU18Q", Handle: "@ABCNews"},
	{Key: "cbsnews", Name: "CBS News 24/7", Country: "US", Lang: "en", YouTube: "UC8p1vwvWtl6T73JiExfWs1g", Handle: "@CBSNews"},
	{Key: "livenow", Name: "LiveNOW from FOX", Country: "US", Lang: "en", YouTube: "UCJg9wBPyKMNA5sRDnvzmkdg", Handle: "@LiveNOWFOX"},
	{Key: "cbcnews", Name: "CBC News", Country: "CA", Lang: "en", YouTube: "UCuFFtHWoLl5fauMMD5Ww2jA", Handle: "@CBCNews"},
	{Key: "cnnbrasil", Name: "CNN Brasil", Country: "BR", Lang: "pt", YouTube: "UCvdwhh_fDyWccR42-rReZLw", Handle: "@CNNbrasil"},
	{Key: "milenio", Name: "Milenio", Country: "MX", Lang: "es", YouTube: "UCFxHplbcoJK9m70c4VyTIxg", Handle: "@Milenio"},

	// Asia and Oceania.
	{Key: "abcnews-au", Name: "ABC News Australia", Country: "AU", Lang: "en", YouTube: "UCVgO39Bk5sMo66-6o6Spn6Q", Handle: "@abcnewsaustralia", Covers: []string{"NZ", "PG", "FJ"}},
	{Key: "ndtv", Name: "NDTV", Country: "IN", Lang: "en", YouTube: "UCZFMm1mMw0F81Z37aaEzTUA", Handle: "@ndtv"},
	{Key: "indiatoday", Name: "India Today", Country: "IN", Lang: "en", YouTube: "UCYPvAwZP8pZhSMW8qs7cVCw", Handle: "@IndiaToday"},
	{Key: "aajtak", Name: "Aaj Tak", Country: "IN", Lang: "hi", YouTube: "UCt4t-jeY85JegMlZ-E5UWtA", Handle: "@aajtak"},
	{Key: "geonews", Name: "Geo News", Country: "PK", Lang: "ur", YouTube: "UC_vt34wimdCzdkrzVejwX9g", Handle: "@GeoNews"},
	{Key: "ytn", Name: "YTN", Country: "KR", Lang: "ko", YouTube: "UChlgI3UHCOnwUGzWzbJ3H5w", Handle: "@ytnnews24"},
	{Key: "tvbs", Name: "TVBS NEWS", Country: "TW", Lang: "zh", YouTube: "UC5nwNW4KdC0SzrhF9BXEYOQ", Handle: "@TVBSNEWS01"},
	{Key: "abscbn", Name: "ABS-CBN News", Country: "PH", Lang: "tl", YouTube: "UCE2606prvXQc_noEqKxVJXA", Handle: "@ABSCBNNews"},

	// Space and science.
	{Key: "nasa", Name: "NASA", Country: "US", Lang: "en", YouTube: "UCLA_DiR1FfKNvjuUpBHmylQ", Handle: "@NASA", Topic: "science"},
}
