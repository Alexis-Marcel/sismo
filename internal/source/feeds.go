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
// continent (public broadcasters, wires and national leaders, in English,
// French, German, Spanish, Italian, Portuguese, Arabic and Finnish), no
// country weighing more than its share, then international bodies, tech and
// AI, science and climate. Who wants their own country's politics or economy
// lists them in SISMO_FEEDS_FILE. Each was checked to answer with a valid feed
// of recent items (December 2026). A feed with no topic is a general front
// page.
func DefaultFeeds() []Feed {
	return []Feed{
		// France
		{URL: "https://www.lemonde.fr/international/rss_full.xml", Name: "Le Monde International", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.france24.com/fr/rss", Name: "France 24", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.france24.com/en/rss", Name: "France 24 English", Country: "FR", Lang: "en", Topics: geo},
		{URL: "https://www.francetvinfo.fr/monde.rss", Name: "franceinfo Monde", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.rfi.fr/fr/rss", Name: "RFI", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.liberation.fr/arc/outboundfeeds/rss-all/?outputType=xml", Name: "Libération", Country: "FR", Lang: "fr"},
		{URL: "https://www.courrierinternational.com/feed/all/rss.xml", Name: "Courrier international", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.lemonde.fr/rss/une.xml", Name: "Le Monde", Country: "FR", Lang: "fr"},
		{URL: "https://www.francetvinfo.fr/titres.rss", Name: "franceinfo", Country: "FR", Lang: "fr"},
		{URL: "https://www.lefigaro.fr/rss/figaro_international.xml", Name: "Le Figaro International", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.lemonde.fr/afrique/rss_full.xml", Name: "Le Monde Afrique", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.lemonde.fr/pixels/rss_full.xml", Name: "Le Monde Pixels", Country: "FR", Lang: "fr", Topics: tech},
		{URL: "https://next.ink/feed/", Name: "Next", Country: "FR", Lang: "fr", Topics: tech},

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
		{URL: "https://www.spiegel.de/international/index.rss", Name: "Der Spiegel International", Country: "DE", Lang: "en", Topics: geo},
		{URL: "https://www.faz.net/rss/aktuell/", Name: "FAZ", Country: "DE", Lang: "de"},
		{URL: "https://e00-elmundo.uecdn.es/elmundo/rss/internacional.xml", Name: "El Mundo Internacional", Country: "ES", Lang: "es", Topics: geo},
		{URL: "https://www.repubblica.it/rss/esteri/rss2.0.xml", Name: "la Repubblica Esteri", Country: "IT", Lang: "it", Topics: geo},
		{URL: "https://www.rte.ie/news/rss/news-headlines.xml", Name: "RTÉ News", Country: "IE", Lang: "en"},
		{URL: "https://notesfrompoland.com/feed/", Name: "Notes from Poland", Country: "PL", Lang: "en"},
		{URL: "https://www.rferl.org/api/epiqq", Name: "Radio Free Europe/Radio Liberty", Country: "CZ", Lang: "en", Topics: geo},
		{URL: "https://balkaninsight.com/feed/", Name: "Balkan Insight", Country: "RS", Lang: "en", Topics: geo},
		{URL: "https://www.dailysabah.com/rss/world", Name: "Daily Sabah World", Country: "TR", Lang: "en", Topics: geo},
		{URL: "https://www.yle.fi/rss/uutiset/tuoreimmat", Name: "Yle Uutiset", Country: "FI", Lang: "fi"},
		{URL: "https://www.thelocal.se/feeds/rss.php", Name: "The Local Sweden", Country: "SE", Lang: "en"},
		{URL: "https://www.kyivpost.com/feed", Name: "Kyiv Post", Country: "UA", Lang: "en", Topics: geo},
		{URL: "https://www.themoscowtimes.com/rss/news", Name: "The Moscow Times", Country: "NL", Lang: "en", Topics: geo},
		{URL: "https://www.euractiv.com/feed/", Name: "Euractiv", Country: "BE", Lang: "en", Topics: pol},
		{URL: "https://www.theregister.com/headlines.atom", Name: "The Register", Country: "GB", Lang: "en", Topics: tech},

		// Americas
		{URL: "https://rss.nytimes.com/services/xml/rss/nyt/World.xml", Name: "The New York Times World", Country: "US", Lang: "en", Topics: geo},
		{URL: "https://feeds.npr.org/1004/rss.xml", Name: "NPR World", Country: "US", Lang: "en", Topics: geo},
		{URL: "https://www.cnbc.com/id/100727362/device/rss/rss.html", Name: "CNBC World", Country: "US", Lang: "en", Topics: eco},
		{URL: "https://www.infobae.com/arc/outboundfeeds/rss/", Name: "Infobae", Country: "AR", Lang: "es"},
		{URL: "https://www.clarin.com/rss/mundo/", Name: "Clarín Mundo", Country: "AR", Lang: "es", Topics: geo},
		{URL: "https://www.latimes.com/world-nation/rss2.0.xml", Name: "Los Angeles Times World", Country: "US", Lang: "en", Topics: geo},
		{URL: "https://www.pbs.org/newshour/feeds/rss/world", Name: "PBS NewsHour World", Country: "US", Lang: "en", Topics: geo},
		{URL: "https://feeds.bloomberg.com/markets/news.rss", Name: "Bloomberg Markets", Country: "US", Lang: "en", Topics: eco},
		{URL: "https://feeds.content.dowjones.io/public/rss/mw_topstories", Name: "MarketWatch", Country: "US", Lang: "en", Topics: eco},
		{URL: "https://g1.globo.com/rss/g1/mundo/", Name: "g1 Mundo", Country: "BR", Lang: "pt", Topics: geo},
		{URL: "https://feeds.folha.uol.com.br/mundo/rss091.xml", Name: "Folha Mundo", Country: "BR", Lang: "pt", Topics: geo},
		{URL: "https://www.jornada.com.mx/rss/mundo.xml", Name: "La Jornada Mundo", Country: "MX", Lang: "es", Topics: geo},
		{URL: "https://www.eltiempo.com/rss/mundo.xml", Name: "El Tiempo Mundo", Country: "CO", Lang: "es", Topics: geo},
		{URL: "https://www.batimes.com.ar/feed", Name: "Buenos Aires Times", Country: "AR", Lang: "en"},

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
		{URL: "https://www.haaretz.com/srv/haaretz-latest-headlines", Name: "Haaretz", Country: "IL", Lang: "en"},
		{URL: "https://www.thenationalnews.com/arc/outboundfeeds/rss/?outputType=xml", Name: "The National", Country: "AE", Lang: "en"},
		{URL: "https://www.al-monitor.com/rss", Name: "Al-Monitor", Country: "US", Lang: "en", Topics: geo},
		{URL: "https://www.tehrantimes.com/rss", Name: "Tehran Times", Country: "IR", Lang: "en"},
		{URL: "https://www.aljazeera.net/aljazeerarss/a7c186be-1baa-4bd4-9d80-a84db769f779/73d0e1b4-532f-45ef-b135-bfdff8b8cab9", Name: "Al Jazeera Arabic", Country: "QA", Lang: "ar"},
		{URL: "https://feeds.bbci.co.uk/arabic/rss.xml", Name: "BBC Arabic", Country: "GB", Lang: "ar"},
		{URL: "https://www.bbc.com/afrique/index.xml", Name: "BBC Afrique", Country: "GB", Lang: "fr", Topics: geo},
		{URL: "https://www.jeuneafrique.com/feed/", Name: "Jeune Afrique", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.rfi.fr/fr/afrique/rss", Name: "RFI Afrique", Country: "FR", Lang: "fr", Topics: geo},
		{URL: "https://www.theafricareport.com/feed/", Name: "The Africa Report", Country: "FR", Lang: "en", Topics: geo},
		{URL: "https://nation.africa/kenya/rss.xml", Name: "Daily Nation", Country: "KE", Lang: "en"},
		{URL: "https://punchng.com/feed/", Name: "Punch", Country: "NG", Lang: "en"},
		{URL: "https://www.myjoyonline.com/feed/", Name: "MyJoyOnline", Country: "GH", Lang: "en"},
		{URL: "https://www.thehindu.com/news/national/feeder/default.rss", Name: "The Hindu National", Country: "IN", Lang: "en"},
		{URL: "https://indianexpress.com/section/world/feed/", Name: "The Indian Express World", Country: "IN", Lang: "en", Topics: geo},
		{URL: "https://www.channelnewsasia.com/rssfeeds/8395884", Name: "CNA", Country: "SG", Lang: "en"},
		{URL: "https://www.bangkokpost.com/rss/data/world.xml", Name: "Bangkok Post World", Country: "TH", Lang: "en", Topics: geo},
		{URL: "https://www.rappler.com/feed/", Name: "Rappler", Country: "PH", Lang: "en"},
		{URL: "https://www.taipeitimes.com/xml/index.rss", Name: "Taipei Times", Country: "TW", Lang: "en"},
		{URL: "https://thediplomat.com/feed/", Name: "The Diplomat", Country: "JP", Lang: "en", Topics: geo},
		{URL: "https://www.smh.com.au/rss/world.xml", Name: "The Sydney Morning Herald World", Country: "AU", Lang: "en", Topics: geo},

		// Analysis and investigations
		{URL: "https://www.economist.com/international/rss.xml", Name: "The Economist International", Country: "GB", Lang: "en", Topics: geo},
		{URL: "https://www.economist.com/finance-and-economics/rss.xml", Name: "The Economist Finance", Country: "GB", Lang: "en", Topics: eco},
		{URL: "https://www.bellingcat.com/feed/", Name: "Bellingcat", Country: "NL", Lang: "en", Topics: geo},
		{URL: "https://www.icij.org/feed/", Name: "ICIJ", Country: "US", Lang: "en"},

		// Tech and AI
		{URL: "https://feeds.arstechnica.com/arstechnica/index", Name: "Ars Technica", Country: "US", Lang: "en", Topics: tech},
		{URL: "https://www.theverge.com/rss/index.xml", Name: "The Verge", Country: "US", Lang: "en", Topics: tech},
		{URL: "https://techcrunch.com/feed/", Name: "TechCrunch", Country: "US", Lang: "en", Topics: tech},
		{URL: "https://www.wired.com/feed/rss", Name: "Wired", Country: "US", Lang: "en", Topics: tech},
		{URL: "https://www.technologyreview.com/feed/", Name: "MIT Technology Review", Country: "US", Lang: "en", Topics: techAI},
		{URL: "https://www.theguardian.com/technology/rss", Name: "The Guardian Technology", Country: "GB", Lang: "en", Topics: tech},
		{URL: "https://feeds.bbci.co.uk/news/technology/rss.xml", Name: "BBC Technology", Country: "GB", Lang: "en", Topics: tech},
		{URL: "https://lwn.net/headlines/rss", Name: "LWN", Country: "US", Lang: "en", Topics: tech},
		{URL: "https://openai.com/news/rss.xml", Name: "OpenAI", Country: "US", Lang: "en", Topics: ai},
		{URL: "https://blog.google/technology/ai/rss/", Name: "Google AI", Country: "US", Lang: "en", Topics: ai},
		{URL: "https://deepmind.google/blog/rss.xml", Name: "Google DeepMind", Country: "GB", Lang: "en", Topics: ai},
		{URL: "https://huggingface.co/blog/feed.xml", Name: "Hugging Face", Country: "US", Lang: "en", Topics: ai},
		{URL: "https://spectrum.ieee.org/feeds/feed.rss", Name: "IEEE Spectrum", Country: "US", Lang: "en", Topics: tech},
		{URL: "https://restofworld.org/feed/latest/", Name: "Rest of World", Country: "US", Lang: "en", Topics: tech},
		{URL: "https://www.404media.co/rss/", Name: "404 Media", Country: "US", Lang: "en", Topics: tech},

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
		{URL: "https://www.nasa.gov/news-release/feed/", Name: "NASA", Country: "US", Lang: "en", Topics: sci},
		{URL: "https://phys.org/rss-feed/", Name: "Phys.org", Country: "GB", Lang: "en", Topics: sci},
		{URL: "https://www.scientificamerican.com/platform/syndication/rss/", Name: "Scientific American", Country: "US", Lang: "en", Topics: sci},
		{URL: "https://news.mongabay.com/feed/", Name: "Mongabay", Country: "US", Lang: "en", Topics: climate},
		{URL: "https://grist.org/feed/", Name: "Grist", Country: "US", Lang: "en", Topics: climate},
		{URL: "https://e360.yale.edu/feed.xml", Name: "Yale Environment 360", Country: "US", Lang: "en", Topics: climate},
	}
}
