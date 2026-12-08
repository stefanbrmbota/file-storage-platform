package seclog

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
)

// maxPanicLen ogranicava duzinu poruke panic-a u logu.
const maxPanicLen = 200

// Recover hvata panic u handleru. U log (nivo ERROR) ide samo poruka panic-a,
// metoda i putanja bez query-ja; stack trace se ne ispisuje. Klijent dobija 500
// sa {"error": "internal error"}, bez detalja. Ako je odgovor vec poceo, samo se
// loguje. http.ErrAbortHandler se prosledjuje dalje (net/http ga tiho obradi).
func Recover(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tw := &trackWriter{ResponseWriter: w}
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			logger.Error("neocekivana greska u obradi zahteva",
				"panic", Sanitize(fmt.Sprint(v), maxPanicLen),
				"method", r.Method,
				"path", Path(r),
			)
			if tw.wrote {
				return
			}
			h := w.Header()
			h.Set("Content-Type", "application/json")
			h.Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "internal error"})
		}()
		next.ServeHTTP(tw, r)
	})
}

// trackWriter pamti da li je odgovor poceo.
type trackWriter struct {
	http.ResponseWriter
	wrote bool
}

func (t *trackWriter) WriteHeader(status int) {
	t.wrote = true
	t.ResponseWriter.WriteHeader(status)
}

func (t *trackWriter) Write(p []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(p)
}

// Unwrap omogucava http.ResponseController-u da dodje do pravog writer-a.
func (t *trackWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }

// Flush prosledjuje Flush (npr. za streaming odgovore) ako ga writer podrzava.
func (t *trackWriter) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		t.wrote = true
		f.Flush()
	}
}
