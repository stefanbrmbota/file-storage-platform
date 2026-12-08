package tlsutil

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// transportOf vraća *http.Transport ispod LogFailures omotača.
func transportOf(t *testing.T, rt http.RoundTripper) *http.Transport {
	t.Helper()
	lt, ok := rt.(loggingTransport)
	if !ok {
		t.Fatalf("transport nije omotan sa LogFailures: %T", rt)
	}
	tr, ok := lt.next.(*http.Transport)
	if !ok {
		t.Fatalf("ispod omotaca nije *http.Transport: %T", lt.next)
	}
	return tr
}

func TestNewTransport_PoolAndTimeoutsConfigured(t *testing.T) {
	rt, err := NewTransport("", nil)
	if err != nil {
		t.Fatal(err)
	}
	tr := transportOf(t, rt)
	p := DefaultPool
	checks := []struct {
		name      string
		got, want any
	}{
		{"TLSHandshakeTimeout", tr.TLSHandshakeTimeout, p.TLSHandshakeTimeout},
		{"ResponseHeaderTimeout", tr.ResponseHeaderTimeout, p.ResponseHeaderTimeout},
		{"ExpectContinueTimeout", tr.ExpectContinueTimeout, p.ExpectContinueTimeout},
		{"MaxIdleConns", tr.MaxIdleConns, p.MaxIdleConns},
		{"MaxIdleConnsPerHost", tr.MaxIdleConnsPerHost, p.MaxIdleConnsPerHost},
		{"MaxConnsPerHost", tr.MaxConnsPerHost, p.MaxConnsPerHost},
		{"IdleConnTimeout", tr.IdleConnTimeout, p.IdleConnTimeout},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, ocekivano %v", c.name, c.got, c.want)
		}
	}
	if tr.DialContext == nil {
		t.Error("DialContext nije postavljen (nema roka za uspostavljanje veze)")
	}
	if tr.Proxy != nil {
		t.Error("pozivi izmedju servisa ne smeju ici kroz proxy iz okruzenja")
	}
}

func TestDefaultPool_EveryLimitSet(t *testing.T) {
	p := DefaultPool
	for name, d := range map[string]time.Duration{
		"DialTimeout": p.DialTimeout, "TLSHandshakeTimeout": p.TLSHandshakeTimeout,
		"ResponseHeaderTimeout": p.ResponseHeaderTimeout, "IdleConnTimeout": p.IdleConnTimeout,
	} {
		if d <= 0 {
			t.Errorf("%s nije postavljen", name)
		}
	}
	if p.MaxIdleConnsPerHost <= 2 {
		t.Errorf("MaxIdleConnsPerHost = %d; Go podrazumeva 2, sto ne ponovo koristi veze pod opterecenjem", p.MaxIdleConnsPerHost)
	}
	if p.MaxConnsPerHost <= 0 || p.MaxConnsPerHost < p.MaxIdleConnsPerHost {
		t.Errorf("MaxConnsPerHost = %d mora biti > 0 i >= MaxIdleConnsPerHost", p.MaxConnsPerHost)
	}
}

func TestNewClient_RequiresTimeout(t *testing.T) {
	if _, err := NewClient("", 0, nil); err == nil {
		t.Fatal("klijent bez roka je prihvacen")
	}
}

func TestNewClient_HeaderTimeoutFollowsConfiguredTimeout(t *testing.T) {
	c, err := NewClient("", 9*time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Timeout != 9*time.Second {
		t.Errorf("Client.Timeout = %v", c.Timeout)
	}
	if got := transportOf(t, c.Transport).ResponseHeaderTimeout; got != 9*time.Second {
		t.Errorf("ResponseHeaderTimeout = %v, ocekivano 9s (rok iz konfiguracije)", got)
	}
}

// Servis koji prima vezu, ali ne odgovara: poziv se prekida posle roka, ne visi.
func TestNewClient_HangingServiceTimesOut(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	c, err := NewClient("", 150*time.Millisecond, nil)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	resp, err := c.Get(srv.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("poziv servisa koji ne odgovara je uspeo")
	}
	var nerr net.Error
	if !errors.As(err, &nerr) || !nerr.Timeout() {
		t.Errorf("greska nije timeout: %v", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("poziv je cekao %v, rok je 150ms", took)
	}
}

// Rok poziva (context) je kraći od roka klijenta: važi kraći.
func TestNewClient_PerCallContextDeadlineWins(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	c, err := NewClient("", 10*time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	start := time.Now()
	resp, err := c.Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("poziv je uspeo posle isteka roka")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ocekivan context.DeadlineExceeded, dobijeno %v", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("poziv je cekao %v, rok poziva je 100ms", took)
	}
}

// Uzastopni pozivi koriste istu TCP vezu (keep-alive), ne otvaraju novu.
func TestNewClient_ReusesConnections(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	c, err := NewClient("", 2*time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		resp, err := c.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if n := conns.Load(); n != 1 {
		t.Errorf("otvoreno %d veza za 5 uzastopnih poziva, ocekivana 1", n)
	}
}
