package brief

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

// TestBuildLive prints a briefing from a real database:
// SISMO_LIVE=1 SISMO_DB=<copy> SISMO_EMBED_URL=http://localhost:11436 SISMO_EMBED_MODEL=sismo-embed
func TestBuildLive(t *testing.T) {
	if os.Getenv("SISMO_LIVE") != "1" || os.Getenv("SISMO_DB") == "" {
		t.Skip("set SISMO_LIVE=1 and SISMO_DB")
	}
	st, err := store.Open(os.Getenv("SISMO_DB"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	emb := embed.NewHTTP(os.Getenv("SISMO_EMBED_URL"), os.Getenv("SISMO_EMBED_MODEL"), "", &http.Client{Timeout: time.Minute})
	b, err := Build(context.Background(), st, emb, Params{Country: "FR", Neighbors: true, Interests: []string{
		"Formula 1|F1|Formule 1|Formel 1|Fórmula 1|Grand Prix|Verstappen|Hamilton|FIA",
		"mécanique|moteur|engine|automobile|industrie",
		"maths|mathématiques|mathematics|theorem|théorème|mathematician|Mathematik",
		"écologie|climat|climate|environnement|environment|biodiversité|biodiversity|Klimawandel|cambio climático|COP",
		"IA|intelligence artificielle|AI|artificial intelligence|KI|OpenAI|Anthropic|ChatGPT|LLM",
		"climat", "tech",
	}, Since: 7 * 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range b.Sections {
		t.Logf("== %s (%s)", s.Key, s.Title)
		for _, e := range s.Events {
			t.Logf("   %-60.60s | %s", e.Title, e.Why)
		}
	}
}
