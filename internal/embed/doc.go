// Package embed turns texts into vectors that are close when their meaning is.
//
// NewHTTP talks to any OpenAI-compatible /v1/embeddings endpoint: Ollama,
// OpenAI, Mistral, Hugging Face text-embeddings-inference. NewHash needs no
// model at all: it hashes words and character trigrams, so sismo runs (and its
// tests run) offline; it only groups headlines that share words, in one
// language. Every vector returned is L2-normalised, so a dot product is a
// cosine similarity.
//
// The HTTP embedder fails fast when its server is away (a sleeping machine of
// the LAN, say): it gives up connecting after DialTimeout (3 seconds), and
// after a failure it stops calling the server for 30 seconds, doubled at each
// failure in a row up to 10 minutes (WithBreaker), failing at once with
// ErrUnavailable meanwhile. It logs one line when the server goes down and one
// when it is back. The caller keeps its texts for later (see engine).
//
// The recommended model is paraphrase-multilingual on Ollama: it separates
// "same story in another language" from "another story on the same subject"
// best on short headlines (see cluster.DefaultThreshold) and is fast. On a
// CPU-only Ollama (Docker on a Mac, a NAS), cap its threads: with all cores
// and a busy machine, embedding slows tenfold (about 1 headline per second).
// A model made with this Modelfile reached about 50 headlines per second on a
// 10-core Apple Silicon Mac under load, bge-m3 about 15:
//
//	FROM paraphrase-multilingual
//	PARAMETER num_thread 6
//
// (ollama create sismo-embed -f Modelfile, then use the model "sismo-embed").
// Which machines can keep up with the world feed: docs/embedding-hardware.md.
package embed
