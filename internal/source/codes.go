package source

import "strings"

// fipsToISO maps the FIPS 10-4 country codes GDELT uses to ISO 3166-1 alpha-2.
// Several FIPS codes are valid ISO codes of another country (AS is Australia,
// AU Austria, CH China, GM Germany...): a code missing here is dropped, never
// passed through.
var fipsToISO = map[string]string{
	"AC": "AG", "AE": "AE", "AF": "AF", "AG": "DZ", "AJ": "AZ", "AL": "AL", "AM": "AM",
	"AO": "AO", "AR": "AR", "AS": "AU", "AU": "AT", "BA": "BH", "BB": "BB", "BC": "BW",
	"BE": "BE", "BF": "BS", "BG": "BD", "BH": "BZ", "BK": "BA", "BL": "BO", "BM": "MM",
	"BN": "BJ", "BO": "BY", "BP": "SB", "BR": "BR", "BT": "BT", "BU": "BG", "BX": "BN",
	"BY": "BI", "CA": "CA", "CB": "KH", "CD": "TD", "CE": "LK", "CF": "CG", "CG": "CD",
	"CH": "CN", "CI": "CL", "CJ": "KY", "CM": "CM", "CO": "CO", "CS": "CR", "CT": "CF",
	"CU": "CU", "CY": "CY", "DA": "DK", "DJ": "DJ", "DO": "DM", "DR": "DO", "EC": "EC",
	"EG": "EG", "EI": "IE", "EK": "GQ", "EN": "EE", "ER": "ER", "ES": "SV", "ET": "ET",
	"EZ": "CZ", "FI": "FI", "FJ": "FJ", "FO": "FO", "FR": "FR", "GA": "GM", "GB": "GA",
	"GG": "GE", "GH": "GH", "GJ": "GD", "GL": "GL", "GM": "DE", "GR": "GR", "GT": "GT",
	"GV": "GN", "GY": "GY", "HA": "HT", "HK": "HK", "HO": "HN", "HR": "HR", "HU": "HU",
	"IC": "IS", "ID": "ID", "IN": "IN", "IR": "IR", "IS": "IL", "IT": "IT", "IV": "CI",
	"IZ": "IQ", "JA": "JP", "JE": "JE", "JM": "JM", "JO": "JO", "KE": "KE", "KG": "KG",
	"KN": "KP", "KS": "KR", "KU": "KW", "KV": "XK", "KZ": "KZ", "LA": "LA", "LE": "LB",
	"LG": "LV", "LH": "LT", "LI": "LR", "LO": "SK", "LS": "LI", "LT": "LS", "LU": "LU",
	"LY": "LY", "MA": "MG", "MD": "MD", "MG": "MN", "MI": "MW", "MJ": "ME", "MK": "MK",
	"ML": "ML", "MN": "MC", "MO": "MA", "MP": "MU", "MR": "MR", "MT": "MT", "MU": "OM",
	"MV": "MV", "MX": "MX", "MY": "MY", "MZ": "MZ", "NG": "NE", "NH": "VU", "NI": "NG",
	"NL": "NL", "NO": "NO", "NP": "NP", "NU": "NI", "NZ": "NZ", "OD": "SS", "PA": "PY",
	"PE": "PE", "PK": "PK", "PL": "PL", "PM": "PA", "PO": "PT", "PP": "PG", "QA": "QA",
	"RB": "RS", "RE": "RE", "RI": "RS", "RO": "RO", "RP": "PH", "RS": "RU", "RW": "RW", "SA": "SA",
	"SE": "SC", "SF": "ZA", "SG": "SN", "SI": "SI", "SL": "SL", "SN": "SG", "SO": "SO",
	"SP": "ES", "SU": "SD", "SW": "SE", "SY": "SY", "SZ": "CH", "TD": "TT", "TH": "TH",
	"TI": "TJ", "TO": "TG", "TS": "TN", "TT": "TL", "TU": "TR", "TW": "TW", "TX": "TM",
	"TZ": "TZ", "UG": "UG", "UK": "GB", "UP": "UA", "US": "US", "UV": "BF", "UY": "UY",
	"UZ": "UZ", "VC": "VC", "VE": "VE", "VM": "VN", "WA": "NA", "WE": "PS", "GZ": "PS",
	"WI": "EH", "YM": "YE", "ZA": "ZM", "ZI": "ZW",
}

// langToISO1 maps ISO 639-2 (bibliographic and terminology) and 639-3 codes
// to ISO 639-1.
var langToISO1 = map[string]string{
	"afr": "af", "amh": "am", "ara": "ar", "aze": "az", "bel": "be", "ben": "bn",
	"bos": "bs", "bul": "bg", "cat": "ca", "ces": "cs", "cze": "cs", "dan": "da",
	"deu": "de", "ger": "de", "ell": "el", "gre": "el", "eng": "en", "est": "et",
	"eus": "eu", "baq": "eu", "fas": "fa", "per": "fa", "fin": "fi", "fra": "fr",
	"fre": "fr", "glg": "gl", "guj": "gu", "hau": "ha", "heb": "he", "hin": "hi",
	"hrv": "hr", "hun": "hu", "hye": "hy", "arm": "hy", "ind": "id", "isl": "is",
	"ice": "is", "ita": "it", "jpn": "ja", "kat": "ka", "geo": "ka", "kaz": "kk",
	"khm": "km", "kan": "kn", "kor": "ko", "kur": "ku", "lav": "lv", "lit": "lt",
	"mal": "ml", "mar": "mr", "mkd": "mk", "mac": "mk", "mon": "mn", "msa": "ms",
	"may": "ms", "mya": "my", "bur": "my", "nep": "ne", "nld": "nl", "dut": "nl",
	"nor": "no", "nob": "nb", "nno": "nn", "ori": "or", "pan": "pa", "pol": "pl",
	"por": "pt", "pus": "ps", "ron": "ro", "rum": "ro", "rus": "ru", "sin": "si",
	"slk": "sk", "slo": "sk", "slv": "sl", "som": "so", "spa": "es", "sqi": "sq",
	"alb": "sq", "srp": "sr", "swa": "sw", "swe": "sv", "tam": "ta", "tel": "te",
	"tgl": "tl", "fil": "tl", "tha": "th", "tir": "ti", "tur": "tr", "ukr": "uk",
	"urd": "ur", "uzb": "uz", "vie": "vi", "yor": "yo", "zho": "zh", "chi": "zh",
	"cym": "cy", "wel": "cy", "gle": "ga", "lao": "lo", "tgk": "tg", "tuk": "tk",
	"kir": "ky", "mlt": "mt", "ltz": "lb", "zul": "zu", "xho": "xh", "sna": "sn",
}

// outletCountries are the countries of outlets whose domain does not tell.
var outletCountries = map[string]string{
	"nytimes.com": "US", "washingtonpost.com": "US", "wsj.com": "US", "cnn.com": "US",
	"foxnews.com": "US", "apnews.com": "US", "bloomberg.com": "US", "npr.org": "US",
	"cnbc.com": "US", "politico.com": "US", "usatoday.com": "US", "latimes.com": "US",
	"nbcnews.com": "US", "cbsnews.com": "US", "abcnews.go.com": "US", "axios.com": "US",
	"forbes.com": "US", "businessinsider.com": "US", "newsweek.com": "US", "thehill.com": "US",
	"fool.com": "US", "medscape.com": "US", "yahoo.com": "US", "msn.com": "US",
	"theverge.com": "US", "arstechnica.com": "US", "techcrunch.com": "US", "wired.com": "US",
	"technologyreview.com": "US", "sciencedaily.com": "US", "statnews.com": "US",
	"insideclimatenews.org": "US", "quantamagazine.org": "US", "lwn.net": "US",
	"news.ycombinator.com": "US", "arxiv.org": "US", "openai.com": "US", "anthropic.com": "US",
	"huggingface.co": "US", "blog.google": "US", "deepmind.google": "GB",
	"simonwillison.net": "US", "theatlantic.com": "US", "vox.com": "US",
	"reuters.com": "GB", "bbc.com": "GB", "theguardian.com": "GB", "economist.com": "GB",
	"ft.com": "GB", "nature.com": "GB", "newscientist.com": "GB", "carbonbrief.org": "GB",
	"middleeasteye.net": "GB", "dailymail.com": "GB",
	"aljazeera.com": "QA", "aljazeera.net": "QA", "france24.com": "FR", "euronews.com": "FR",
	"numerama.com": "FR", "next.ink": "FR", "reporterre.net": "FR", "dw.com": "DE",
	"politico.eu": "BE", "elpais.com": "ES", "scmp.com": "HK", "straitstimes.com": "SG",
	"arabnews.com": "SA", "indiatimes.com": "IN", "thehindu.com": "IN",
	"hindustantimes.com": "IN", "ndtv.com": "IN", "sentinelassam.com": "IN",
	"webindia123.com": "IN", "prokerala.com": "IN", "ghanamma.com": "GH",
	"srilankasource.com": "LK", "haberler.com": "TR", "baomoi.com": "VN",
	"xinhuanet.com": "CN", "rt.com": "RU", "tass.com": "RU", "kyivindependent.com": "UA",
	"mercopress.com": "UY", "koreatimes.co.kr": "KR", "japantimes.co.jp": "JP",
}

// genericTLDs are country-code TLDs that are used without regard to the country.
var genericTLDs = map[string]bool{
	"io": true, "ai": true, "co": true, "tv": true, "me": true, "fm": true, "ly": true,
	"gg": true, "to": true, "cc": true, "ws": true, "nu": true, "sh": true, "im": true,
	"eu": true, "su": true,
}

// outletCountry guesses the country of an outlet from its domain: a known
// outlet, else its country-code TLD; "" when it cannot tell.
func outletCountry(dom string) string {
	dom = strings.TrimPrefix(strings.ToLower(dom), "www.")
	for d := dom; d != ""; {
		if c, ok := outletCountries[d]; ok {
			return c
		}
		i := strings.IndexByte(d, '.')
		if i < 0 {
			break
		}
		d = d[i+1:]
	}
	tld := dom[strings.LastIndexByte(dom, '.')+1:]
	if len(tld) != 2 || genericTLDs[tld] {
		return ""
	}
	if tld == "uk" {
		return "GB"
	}
	return strings.ToUpper(tld)
}

// iso1 returns the ISO 639-1 code of an ISO 639-2/3 code, "" if unknown.
func iso1(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	if len(code) == 2 {
		return code
	}
	return langToISO1[code]
}
