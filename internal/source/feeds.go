package source

// Topic hints of the default feeds.
var (
	geo     = []string{"geopolitics"}
	pol     = []string{"politics"}
	eco     = []string{"economy"}
	tech    = []string{"tech"}
	ai      = []string{"ai"}
	techAI  = []string{"tech", "ai"}
	sci     = []string{"science"}
	climate = []string{"climate"}
	health  = []string{"health"}
)

// DefaultFeeds returns the feeds read by default: world news from every
// continent in French, English, German, Spanish and Italian, French politics
// and economy, tech and AI, science and climate. Each was checked to answer
// with a valid feed of recent items (December 2026). A feed with no topic is
// a general front page.
func DefaultFeeds() []Feed {
	return []Feed{
		// France
		{URL: "https://www.lemonde.fr/international/rss_full.xml", Name: "Le Monde International", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.lemonde.fr/politique/rss_full.xml", Name: "Le Monde Politique", Country: "FR", Lang: "fr", Topics: pol},
		{URL: "https://www.lemonde.fr/economie/rss_full.xml", Name: "Le Monde Économie", Country: "FR", Lang: "fr", Topics: eco},
		{URL: "https://www.lemonde.fr/pixels/rss_full.xml", Name: "Le Monde Pixels", Country: "FR", Lang: "fr", Topics: tech},
		{URL: "https://www.lemonde.fr/planete/rss_full.xml", Name: "Le Monde Planète", Country: "FR", Lang: "fr", Topics: climate},
		{URL: "https://www.france24.com/fr/rss", Name: "France 24", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.france24.com/en/rss", Name: "France 24 English", Country: "FR", Lang: "en", Topics: geo},
		{URL: "https://www.francetvinfo.fr/monde.rss", Name: "franceinfo Monde", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.francetvinfo.fr/politique.rss", Name: "franceinfo Politique", Country: "FR", Lang: "fr", Topics: pol},
		{URL: "https://www.francetvinfo.fr/economie.rss", Name: "franceinfo Économie", Country: "FR", Lang: "fr", Topics: eco},
		{URL: "https://www.rfi.fr/fr/rss", Name: "RFI", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.liberation.fr/arc/outboundfeeds/rss-all/?outputType=xml", Name: "Libération", Country: "FR", Lang: "fr"},
		{URL: "https://www.lefigaro.fr/rss/figaro_politique.xml", Name: "Le Figaro Politique", Country: "FR", Lang: "fr", Topics: pol},
		{URL: "https://www.courrierinternational.com/feed/all/rss.xml", Name: "Courrier international", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.mediapart.fr/articles/feed", Name: "Mediapart", Country: "FR", Lang: "fr", Topics: pol},
		{URL: "https://www.bfmtv.com/rss/economie/", Name: "BFM Économie", Country: "FR", Lang: "fr", Topics: eco},
		{URL: "https://www.latribune.fr/feed.xml", Name: "La Tribune", Country: "FR", Lang: "fr", Topics: eco},

		// Europe
		{URL: "https://feeds.bbci.co.uk/news/world/rss.xml", Name: "BBC World", Country: "GB", Lang: "en", Topics: geo},
		{URL: "https://www.theguardian.com/world/rss", Name: "The Guardian World", Country: "GB", Lang: "en", Topics: geo},
		{URL: "https://www.ft.com/world?format=rss", Name: "Financial Times World", Country: "GB", Lang: "en", Topics: eco},
		{URL: "https://www.middleeasteye.net/rss", Name: "Middle East Eye", Country: "GB", Lang: "en", Topics: geo},
		{URL: "https://rss.dw.com/rdf/rss-en-all", Name: "DW", Country: "DE", Lang: "en", Topics: geo},
		{URL: "https://rss.dw.com/xml/rss-de-all", Name: "DW Deutsch", Country: "DE", Lang: "de"},
		{URL: "https://www.tagesschau.de/xml/rss2/", Name: "tagesschau", Country: "DE", Lang: "de"},
		{URL: "https://feeds.elpais.com/mrss-s/pages/ep/site/elpais.com/section/internacional/portada", Name: "El País Internacional", Country: "ES", Lang: "es", Topics: geo},
		{URL: "https://www.ansa.it/sito/notizie/mondo/mondo_rss.xml", Name: "ANSA Mondo", Country: "IT", Lang: "it", Topics: geo},
		{URL: "https://www.politico.eu/feed/", Name: "Politico Europe", Country: "BE", Lang: "en", Topics: pol},
		{URL: "https://www.euronews.com/rss?level=theme&name=news", Name: "Euronews", Country: "FR", Lang: "en", Topics: geo},
		{URL: "https://kyivindependent.com/news-archive/rss/", Name: "The Kyiv Independent", Country: "UA", Lang: "en", Topics: geo},
		{URL: "https://meduza.io/rss/en/all", Name: "Meduza", Country: "LV", Lang: "en", Topics: geo},
		{URL: "https://tass.com/rss/v2.xml", Name: "TASS", Country: "RU", Lang: "en", Topics: geo},

		// Americas
		{URL: "https://rss.nytimes.com/services/xml/rss/nyt/World.xml", Name: "The New York Times World", Country: "US", Lang: "en", Topics: geo},
		{URL: "https://feeds.npr.org/1004/rss.xml", Name: "NPR World", Country: "US", Lang: "en", Topics: geo},
		{URL: "https://www.cnbc.com/id/100727362/device/rss/rss.html", Name: "CNBC World", Country: "US", Lang: "en", Topics: eco},
		{URL: "https://www.infobae.com/arc/outboundfeeds/rss/", Name: "Infobae", Country: "AR", Lang: "es"},
		{URL: "https://www.clarin.com/rss/mundo/", Name: "Clarín Mundo", Country: "AR", Lang: "es", Topics: geo},

		// Middle East, Africa, Asia, Oceania
		{URL: "https://www.aljazeera.com/xml/rss/all.xml", Name: "Al Jazeera", Country: "QA", Lang: "en", Topics: geo},
		{URL: "https://www.africanews.com/feed/rss", Name: "Africanews", Country: "CG", Lang: "en", Topics: geo},
		{URL: "https://allafrica.com/tools/headlines/rdf/latest/headlines.rdf", Name: "AllAfrica", Lang: "en", Topics: geo},
		{URL: "https://www.premiumtimesng.com/feed", Name: "Premium Times", Country: "NG", Lang: "en"},
		{URL: "https://www.dailymaverick.co.za/dmrss/", Name: "Daily Maverick", Country: "ZA", Lang: "en"},
		{URL: "https://www.thehindu.com/news/international/feeder/default.rss", Name: "The Hindu World", Country: "IN", Lang: "en", Topics: geo},
		{URL: "https://timesofindia.indiatimes.com/rssfeeds/296589292.cms", Name: "Times of India World", Country: "IN", Lang: "en", Topics: geo},
		{URL: "https://www.dawn.com/feeds/home", Name: "Dawn", Country: "PK", Lang: "en"},
		{URL: "https://www.scmp.com/rss/91/feed", Name: "South China Morning Post", Country: "HK", Lang: "en", Topics: geo},
		{URL: "https://www.japantimes.co.jp/feed/", Name: "The Japan Times", Country: "JP", Lang: "en"},
		{URL: "https://en.yna.co.kr/RSS/news.xml", Name: "Yonhap", Country: "KR", Lang: "en"},
		{URL: "https://www.straitstimes.com/news/world/rss.xml", Name: "The Straits Times World", Country: "SG", Lang: "en", Topics: geo},
		{URL: "https://www.abc.net.au/news/feed/51120/rss.xml", Name: "ABC News Australia", Country: "AU", Lang: "en"},

		// Tech and AI
		{URL: "https://feeds.arstechnica.com/arstechnica/index", Name: "Ars Technica", Country: "US", Lang: "en", Topics: tech},
		{URL: "https://www.theverge.com/rss/index.xml", Name: "The Verge", Country: "US", Lang: "en", Topics: tech},
		{URL: "https://techcrunch.com/feed/", Name: "TechCrunch", Country: "US", Lang: "en", Topics: tech},
		{URL: "https://www.wired.com/feed/rss", Name: "Wired", Country: "US", Lang: "en", Topics: tech},
		{URL: "https://www.technologyreview.com/feed/", Name: "MIT Technology Review", Country: "US", Lang: "en", Topics: techAI},
		{URL: "https://www.theguardian.com/technology/rss", Name: "The Guardian Technology", Country: "GB", Lang: "en", Topics: tech},
		{URL: "https://feeds.bbci.co.uk/news/technology/rss.xml", Name: "BBC Technology", Country: "GB", Lang: "en", Topics: tech},
		{URL: "https://next.ink/feed/", Name: "Next", Country: "FR", Lang: "fr", Topics: tech},
		{URL: "https://www.numerama.com/feed/", Name: "Numerama", Country: "FR", Lang: "fr", Topics: tech},
		{URL: "https://lwn.net/headlines/rss", Name: "LWN", Country: "US", Lang: "en", Topics: tech},
		{URL: "https://simonwillison.net/atom/everything/", Name: "Simon Willison", Country: "GB", Lang: "en", Topics: ai},
		{URL: "https://openai.com/news/rss.xml", Name: "OpenAI", Country: "US", Lang: "en", Topics: ai},
		{URL: "https://blog.google/technology/ai/rss/", Name: "Google AI", Country: "US", Lang: "en", Topics: ai},
		{URL: "https://deepmind.google/blog/rss.xml", Name: "Google DeepMind", Country: "GB", Lang: "en", Topics: ai},
		{URL: "https://huggingface.co/blog/feed.xml", Name: "Hugging Face", Country: "US", Lang: "en", Topics: ai},

		// Science, climate, health
		{URL: "https://www.nature.com/nature.rss", Name: "Nature", Country: "GB", Lang: "en", Topics: sci},
		{URL: "https://www.sciencedaily.com/rss/all.xml", Name: "ScienceDaily", Country: "US", Lang: "en", Topics: sci},
		{URL: "https://www.newscientist.com/feed/home/", Name: "New Scientist", Country: "GB", Lang: "en", Topics: sci},
		{URL: "https://api.quantamagazine.org/feed/", Name: "Quanta Magazine", Country: "US", Lang: "en", Topics: sci},
		{URL: "https://feeds.bbci.co.uk/news/science_and_environment/rss.xml", Name: "BBC Science", Country: "GB", Lang: "en", Topics: sci},
		{URL: "https://www.carbonbrief.org/feed/", Name: "Carbon Brief", Country: "GB", Lang: "en", Topics: climate},
		{URL: "https://insideclimatenews.org/feed/", Name: "Inside Climate News", Country: "US", Lang: "en", Topics: climate},
		{URL: "https://www.theguardian.com/environment/rss", Name: "The Guardian Environment", Country: "GB", Lang: "en", Topics: climate},
		{URL: "https://reporterre.net/spip.php?page=backend", Name: "Reporterre", Country: "FR", Lang: "fr", Topics: climate},
		{URL: "https://www.statnews.com/feed/", Name: "STAT", Country: "US", Lang: "en", Topics: health},
	}
}
