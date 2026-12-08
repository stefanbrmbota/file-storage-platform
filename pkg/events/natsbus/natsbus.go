// Package natsbus šalje i prima događaje (pkg/events) preko NATS JetStream-a
// (US-46).
//
// Zašto NATS JetStream: jedan mali kontejner, poruke se čuvaju na disku dok ih
// potrošač ne potvrdi, ima trajne (durable) potrošače, ponovnu isporuku i
// uklanjanje duplikata pri slanju. Kafka bi radila isto, ali je teža za lokalni
// razvoj; RabbitMQ nema ugrađeno uklanjanje duplikata po ID-ju poruke.
//
// Teme i tokovi (design 5.5):
//
//	tema       <izvor>.events.<tip>   npr. files.events.file.uploaded
//	tok        <IZVOR>_EVENTS         čuva sve teme jednog izvora (7 dana)
//	potrošač   trajni, po servisu     npr. "analytics" na FILES_EVENTS
//
// Garancije:
//   - Slanje: Nats-Msg-Id = eventId, pa broker odbacuje isti događaj poslat dva
//     puta u roku od DuplicateWindow (npr. ponovljeno slanje posle prekida veze).
//   - Isporuka barem jednom: potrošač potvrđuje (Ack) tek posle uspešne obrade;
//     bez potvrde broker šalje ponovo. Duplikate na strani potrošača uklanja
//     events.Idempotent.
//   - Posle MaxDeliver neuspelih pokušaja događaj ide u tok DEAD_LETTER (tema
//     deadletter.<potrošač>) i loguje se eventId, type i greška, bez payload-a.
package natsbus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
)

// Podešavanja tokova i potrošača.
const (
	StreamMaxAge     = 7 * 24 * time.Hour
	DuplicateWindow  = 2 * time.Minute
	MaxDeliver       = 5
	AckWait          = 30 * time.Second
	DeadLetterStream = "DEAD_LETTER"
	deadLetterPrefix = "deadletter."
)

// ErrNotConnected znači da veza sa brokerom trenutno ne postoji.
var ErrNotConnected = errors.New("natsbus: nema veze sa brokerom")

// redeliveryDelay je pauza pre ponovne isporuke posle neuspele obrade.
var redeliveryDelay = 2 * time.Second

// Config je adresa brokera i token za prijavu (NATS_URL, NATS_TOKEN).
type Config struct {
	URL   string
	Token string
	Name  string // ime klijenta u nadzoru brokera, npr. "files"
}

// Bus je veza sa brokerom.
type Bus struct {
	nc     *nats.Conn
	js     jetstream.JetStream
	logger *slog.Logger
}

// Connect se povezuje na broker. Ako broker još ne radi, ne vraća grešku nego
// se povezuje u pozadini (i ponovo posle svakog prekida), pa servis radi i bez
// brokera; slanje do tada ne uspeva i to se loguje.
func Connect(cfg Config, logger *slog.Logger) (*Bus, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.URL == "" {
		return nil, errors.New("natsbus: NATS_URL nije zadat")
	}
	nc, err := nats.Connect(cfg.URL,
		nats.Name(cfg.Name),
		nats.Token(cfg.Token),
		nats.Timeout(2*time.Second),
		nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2*time.Second),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			if err != nil {
				logger.Warn("veza sa brokerom je prekinuta", "err", err)
			}
		}),
		nats.ReconnectHandler(func(*nats.Conn) { logger.Info("veza sa brokerom je ponovo uspostavljena") }),
	)
	if err != nil {
		return nil, fmt.Errorf("natsbus: %w", err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("natsbus: %w", err)
	}
	return &Bus{nc: nc, js: js, logger: logger}, nil
}

// Close zatvara vezu (posle slanja poruka koje čekaju).
func (b *Bus) Close() {
	_ = b.nc.Drain()
}

// StreamName je ime toka jednog izvora, npr. FILES_EVENTS.
func StreamName(source string) string {
	return strings.ToUpper(source) + "_EVENTS"
}

// EnsureStream pravi (ili ažurira) tok za događaje jednog izvora. Poziva ga
// servis koji emituje događaje, pri pokretanju.
func (b *Bus) EnsureStream(ctx context.Context, source string) error {
	_, err := b.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       StreamName(source),
		Subjects:   []string{events.SubjectPrefix(source) + ">"},
		Storage:    jetstream.FileStorage,
		Retention:  jetstream.LimitsPolicy,
		MaxAge:     StreamMaxAge,
		Duplicates: DuplicateWindow,
	})
	if err != nil {
		return fmt.Errorf("natsbus: tok %s: %w", StreamName(source), err)
	}
	return nil
}

// EnsureStreamInBackground ponavlja EnsureStream dok ne uspe (broker možda još
// nije pokrenut), bez blokiranja pokretanja servisa.
func (b *Bus) EnsureStreamInBackground(ctx context.Context, source string, every time.Duration) {
	go func() {
		for {
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := b.EnsureStream(cctx, source)
			cancel()
			if err == nil {
				b.logger.Info("tok dogadjaja je spreman", "stream", StreamName(source))
				return
			}
			b.logger.Warn("tok dogadjaja jos nije napravljen, pokusavam ponovo", "stream", StreamName(source), "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(every):
			}
		}
	}()
}

// Publish šalje događaj i čeka potvrdu brokera da je sačuvan. Događaj koji
// nije ispravan po katalogu se ne šalje.
func (b *Bus) Publish(ctx context.Context, e events.Event) error {
	if err := e.Validate(); err != nil {
		return err
	}
	// Bez veze sa brokerom odmah odustaje, da radnja korisnika ne čeka rok potvrde.
	if !b.nc.IsConnected() {
		return ErrNotConnected
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if _, err := b.js.Publish(ctx, e.Subject(), data, jetstream.WithMsgID(e.ID)); err != nil {
		return fmt.Errorf("natsbus: slanje %s: %w", e.Type, err)
	}
	return nil
}

// Consume pokreće trajnog potrošača consumer na toku izvora source i svaki
// događaj predaje handleru (obično omotanom sa events.Idempotent). Potrošač
// sa istim imenom nastavlja od poslednjeg potvrđenog događaja i posle
// restarta servisa. Vraća funkciju koja zaustavlja primanje.
func (b *Bus) Consume(ctx context.Context, source, consumer string, h events.Handler) (stop func(), err error) {
	if _, err := b.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:     DeadLetterStream,
		Subjects: []string{deadLetterPrefix + ">"},
		Storage:  jetstream.FileStorage,
		MaxAge:   StreamMaxAge,
	}); err != nil {
		return nil, fmt.Errorf("natsbus: tok %s: %w", DeadLetterStream, err)
	}
	cons, err := b.js.CreateOrUpdateConsumer(ctx, StreamName(source), jetstream.ConsumerConfig{
		Durable:       consumer,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       AckWait,
		MaxDeliver:    MaxDeliver,
		DeliverPolicy: jetstream.DeliverAllPolicy,
	})
	if err != nil {
		return nil, fmt.Errorf("natsbus: potrosac %s: %w", consumer, err)
	}
	cc, err := cons.Consume(func(m jetstream.Msg) { b.handle(ctx, consumer, m, h) })
	if err != nil {
		return nil, fmt.Errorf("natsbus: potrosac %s: %w", consumer, err)
	}
	return cc.Stop, nil
}

func (b *Bus) handle(ctx context.Context, consumer string, m jetstream.Msg, h events.Handler) {
	var e events.Event
	if err := json.Unmarshal(m.Data(), &e); err != nil || e.Validate() != nil {
		// Neispravna poruka nikad neće uspeti: ne ponavlja se, ide u dead letter.
		b.deadLetter(ctx, consumer, m, events.Event{Type: "invalid"}, errors.New("neispravan dogadjaj"))
		return
	}
	err := h(ctx, e)
	if err == nil {
		_ = m.Ack()
		return
	}
	attempt := uint64(1)
	if md, merr := m.Metadata(); merr == nil {
		attempt = md.NumDelivered
	}
	if attempt >= MaxDeliver {
		b.deadLetter(ctx, consumer, m, e, err)
		return
	}
	b.logger.Warn("obrada dogadjaja nije uspela, bice ponovljena",
		"consumer", consumer, "eventId", e.ID, "type", e.Type, "attempt", attempt, "err", err)
	_ = m.NakWithDelay(redeliveryDelay)
}

// deadLetter čuva poruku u toku DEAD_LETTER i prestaje da je isporučuje.
func (b *Bus) deadLetter(ctx context.Context, consumer string, m jetstream.Msg, e events.Event, cause error) {
	b.logger.Error("dogadjaj prebacen u dead letter",
		"consumer", consumer, "eventId", e.ID, "type", e.Type, "err", cause)
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := b.js.Publish(pctx, deadLetterPrefix+consumer, m.Data()); err != nil {
		b.logger.Error("upis u dead letter nije uspeo", "consumer", consumer, "eventId", e.ID, "err", err)
		_ = m.Nak() // poruka se ne gubi: ostaje na toku
		return
	}
	_ = m.Term()
}
