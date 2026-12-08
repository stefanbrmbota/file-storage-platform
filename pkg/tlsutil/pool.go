package tlsutil

import (
	"net"
	"net/http"
	"time"
)

// Pool je podešavanje konekcija i rokova HTTP klijenta za pozive drugih
// servisa (US-49, zahtev 2.6.1). Svaki rok ograničava jednu fazu poziva, pa
// poziv nikad ne čeka večno, čak ni kad pozivalac zaboravi svoj rok:
//
//	DialTimeout            uspostavljanje TCP veze (servis ne postoji ili ne prima veze)
//	TLSHandshakeTimeout    TLS rukovanje (servis prima vezu, ali ne odgovara)
//	ResponseHeaderTimeout  od slanja zahteva do zaglavlja odgovora (servis "visi")
//	ExpectContinueTimeout  čekanje "100 Continue" pre slanja tela
//
// Konekcije se ponovo koriste (keep-alive), pa svaki poziv ne plaća novu TCP i
// TLS vezu, a broj veza ka jednom servisu je ograničen, pa servis koji kasni ne
// može da potroši sve resurse pozivaoca:
//
//	MaxIdleConns         ukupno slobodnih veza u bazenu
//	MaxIdleConnsPerHost  slobodnih veza po servisu (Go podrazumeva samo 2)
//	MaxConnsPerHost      najviše veza ka jednom servisu (aktivne + slobodne)
//	IdleConnTimeout      posle koliko neaktivnosti se slobodna veza zatvara
type Pool struct {
	DialTimeout           time.Duration
	KeepAlive             time.Duration
	TLSHandshakeTimeout   time.Duration
	ResponseHeaderTimeout time.Duration
	ExpectContinueTimeout time.Duration
	MaxIdleConns          int
	MaxIdleConnsPerHost   int
	MaxConnsPerHost       int
	IdleConnTimeout       time.Duration
}

// DefaultPool važi za sve pozive između servisa. Rokovi su kraći od
// podrazumevanog roka celog poziva (FILES_REQUEST_TIMEOUT i slični, 5s), pa se
// zaglavljena faza prekida pre nego što istekne ceo poziv.
var DefaultPool = Pool{
	DialTimeout:           2 * time.Second,
	KeepAlive:             30 * time.Second,
	TLSHandshakeTimeout:   3 * time.Second,
	ResponseHeaderTimeout: 4 * time.Second,
	ExpectContinueTimeout: 1 * time.Second,
	MaxIdleConns:          100,
	MaxIdleConnsPerHost:   20,
	MaxConnsPerHost:       50,
	IdleConnTimeout:       90 * time.Second,
}

// newPooledTransport pravi transport sa podešavanjem p i, ako je caFile zadat,
// TLS-om koji veruje samo tom CA.
func newPooledTransport(caFile string, p Pool) (*http.Transport, error) {
	tlsCfg, err := ClientTLSConfig(caFile)
	if err != nil {
		return nil, err
	}
	return &http.Transport{
		Proxy:                 nil, // pozivi unutar interne mreže ne idu kroz proxy iz okruženja
		DialContext:           (&net.Dialer{Timeout: p.DialTimeout, KeepAlive: p.KeepAlive}).DialContext,
		ForceAttemptHTTP2:     true,
		TLSClientConfig:       tlsCfg,
		TLSHandshakeTimeout:   p.TLSHandshakeTimeout,
		ResponseHeaderTimeout: p.ResponseHeaderTimeout,
		ExpectContinueTimeout: p.ExpectContinueTimeout,
		MaxIdleConns:          p.MaxIdleConns,
		MaxIdleConnsPerHost:   p.MaxIdleConnsPerHost,
		MaxConnsPerHost:       p.MaxConnsPerHost,
		IdleConnTimeout:       p.IdleConnTimeout,
	}, nil
}
