package jobs_test

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/weftwood/weftwood/jobs"
	"github.com/weftwood/weftwood/mail"
	"github.com/weftwood/weftwood/serve"
)

// WelcomeEmail is stored as JSON, so keep it small: IDs rather than records.
type WelcomeEmail struct {
	UserID string
}

var (
	SendWelcome = jobs.NewKind[WelcomeEmail]("send-welcome", jobs.KindOptions{})
	CleanUp     = jobs.NewKind[struct{}]("clean-up", jobs.KindOptions{})
)

func Example() {
	var (
		db      *sql.DB      // opened with the app's driver
		mailer  mail.Sender  // see docs/mail.md
		handler http.Handler // the app
		welcome func(ctx context.Context, userID string) (*mail.Message, error)
	)
	queue, err := jobs.New(db, jobs.Options{Dialect: jobs.Postgres})
	if err != nil {
		log.Fatal(err)
	}
	if err := queue.Migrate(context.Background()); err != nil {
		log.Fatal(err)
	}

	SendWelcome.Handle(queue, func(ctx context.Context, args WelcomeEmail) error {
		msg, err := welcome(ctx, args.UserID)
		if err != nil {
			return err
		}
		// The same ID on every attempt lets mail servers spot a repeat.
		job, _ := jobs.Current(ctx)
		msg.ID = job.ID + "@example.com"
		if err := mailer.Send(ctx, msg); mail.IsPermanent(err) {
			return jobs.Permanent(err)
		} else if err != nil {
			return err
		}
		return nil
	})
	CleanUp.Handle(queue, func(ctx context.Context, _ struct{}) error {
		_, err := db.ExecContext(ctx, "DELETE FROM drafts WHERE expires_at < now()")
		return err
	})
	CleanUp.Schedule(queue, jobs.Daily(3, 30, time.UTC), struct{}{})
	queue.Start()

	err = serve.Run(handler, serve.Options{OnShutdown: func(ctx context.Context) error {
		return errors.Join(queue.Stop(ctx), db.Close())
	}})
	if err != nil {
		log.Fatal(err)
	}
}

// A job stored in the transaction exists only if the user does.
func ExampleQueue_In() {
	signUp := func(ctx context.Context, db *sql.DB, queue *jobs.Queue, id, email string) error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, "INSERT INTO users (id, email) VALUES ($1, $2)", id, email); err != nil {
			return err
		}
		if _, err := SendWelcome.Enqueue(ctx, queue.In(tx), WelcomeEmail{UserID: id}); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		queue.Wake() // optional: start now instead of at the next poll
		return nil
	}
	_ = signUp
}
