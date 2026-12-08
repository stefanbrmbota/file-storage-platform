package natsbus

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// NATS_TOKEN se ne sme pojaviti ni u greškama ni u logu veze (US-70), ni kad
// broker nije dostupan.
func TestTokenNeverReachesLog(t *testing.T) {
	const decoy = "mamac-nats-token-od-najmanje-32-znaka-1"
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	bus, err := Connect(Config{URL: "nats://127.0.0.1:1", Token: decoy, Name: "test"}, logger)
	if err != nil && strings.Contains(err.Error(), decoy) {
		t.Fatalf("greška otkriva token: %v", err)
	}
	if bus != nil {
		time.Sleep(100 * time.Millisecond)
		bus.Close()
	}
	if strings.Contains(buf.String(), decoy) {
		t.Errorf("log sadrži token: %s", buf.String())
	}
}
