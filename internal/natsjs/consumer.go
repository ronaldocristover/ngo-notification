package natsjs

import (
	"context"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"ngo-notification/internal/intake"
)

type Handler func(ctx context.Context, apiKey, idempotencyKey string, body []byte) error

const handlerTimeout = 25 * time.Second

func Consume(ctx context.Context, js jetstream.JetStream, log *slog.Logger, handle Handler) error {
	if log == nil {
		log = slog.Default()
	}
	cons, err := js.CreateOrUpdateConsumer(ctx, StreamName, jetstream.ConsumerConfig{
		Durable:        ConsumerName,
		AckPolicy:      jetstream.AckExplicitPolicy,
		FilterSubjects: []string{StreamSubject},
		AckWait:        30 * time.Second,
		MaxDeliver:     5,
	})
	if err != nil {
		return err
	}

	cc, err := cons.Consume(func(msg jetstream.Msg) {
		apiKey := msg.Headers().Get("X-API-Key")
		idempotencyKey := msg.Headers().Get("Idempotency-Key")
		handleCtx, cancel := context.WithTimeout(context.Background(), handlerTimeout)
		err := handle(handleCtx, apiKey, idempotencyKey, msg.Data())
		cancel()
		if err == nil {
			if aerr := msg.Ack(); aerr != nil {
				log.Error("nats ack failed", "error", aerr)
			}
			return
		}
		if intake.Permanent(err) {
			log.Error("nats permanent intake error", "error", err, "subject", msg.Subject())
			if terr := msg.Term(); terr != nil {
				log.Error("nats term failed", "error", terr)
			}
			return
		}
		log.Error("nats transient intake error", "error", err, "subject", msg.Subject())
		if nerr := msg.Nak(); nerr != nil {
			log.Error("nats nak failed", "error", nerr)
		}
	}, jetstream.ConsumeErrHandler(func(_ jetstream.ConsumeContext, err error) {
		log.Error("nats consume error", "error", err)
	}))
	if err != nil {
		return err
	}
	defer cc.Stop()

	<-ctx.Done()
	return ctx.Err()
}
