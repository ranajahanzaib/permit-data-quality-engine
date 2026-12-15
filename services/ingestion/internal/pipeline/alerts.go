package pipeline

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type alertDestinations struct {
	Webhooks                                          map[string]string
	Emails                                            map[string][]string
	SMTPAddress, SMTPFrom, SMTPUsername, SMTPPassword string
}

func loadAlertDestinations() (alertDestinations, error) {
	d := alertDestinations{SMTPAddress: os.Getenv("ALERT_SMTP_ADDRESS"), SMTPFrom: os.Getenv("ALERT_SMTP_FROM"),
		SMTPUsername: os.Getenv("ALERT_SMTP_USERNAME"), SMTPPassword: os.Getenv("ALERT_SMTP_PASSWORD")}
	for key, dest := range map[string]any{"ALERT_WEBHOOKS": &d.Webhooks, "ALERT_EMAILS": &d.Emails} {
		if raw := os.Getenv(key); raw != "" && json.Unmarshal([]byte(raw), dest) != nil {
			return d, fmt.Errorf("%s must contain a JSON object", key)
		}
	}
	for _, endpoint := range d.Webhooks {
		u, err := url.Parse(endpoint)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
			return d, errors.New("webhook destinations must be HTTPS URLs without credentials or fragments")
		}
	}
	for _, recipients := range d.Emails {
		if len(recipients) == 0 {
			return d, errors.New("email destinations must have recipients")
		}
		for _, recipient := range recipients {
			if _, err := mail.ParseAddress(recipient); err != nil || strings.ContainsAny(recipient, "\r\n") {
				return d, errors.New("invalid alert email destination")
			}
		}
	}
	return d, nil
}

// RunAlerts evaluates policies and delivers the durable notification outbox.
func RunAlerts(ctx context.Context, databaseURL string) error {
	if databaseURL == "" {
		return errors.New("alerts requires DATABASE_URL")
	}
	destinations, err := loadAlertDestinations()
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	deliveryCtx, stopDelivery := context.WithCancel(ctx)
	deliveryDone := make(chan struct{})
	go func() {
		defer close(deliveryDone)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			for deliveryCtx.Err() == nil {
				found, err := deliverAlert(deliveryCtx, pool, destinations)
				if err != nil {
					if deliveryCtx.Err() == nil {
						log.Print("incident notification processing failed")
					}
					break
				}
				if !found {
					break
				}
			}
			select {
			case <-deliveryCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	defer func() { stopDelivery(); <-deliveryDone }()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		cycle, cancel := context.WithTimeout(ctx, 20*time.Second)
		_, err = pool.Exec(cycle, "SELECT evaluate_incident_policies()")
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Print("incident evaluation failed")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func deliverAlert(ctx context.Context, pool *pgxpool.Pool, destinations alertDestinations) (bool, error) {
	var id int64
	var channel string
	var payload []byte
	var attempt int
	_, err := pool.Exec(ctx, `UPDATE incident_notifications SET state='failed',lease_until=NULL
	  WHERE state='sending' AND lease_until<now() AND attempts>=5`)
	if err != nil {
		return false, err
	}
	err = pool.QueryRow(ctx, `WITH due AS (
	  SELECT id FROM incident_notifications WHERE (state='pending' AND available_at<=now())
	    OR (state='sending' AND lease_until<now())
	  ORDER BY available_at,id FOR UPDATE SKIP LOCKED LIMIT 1
	) UPDATE incident_notifications n SET state='sending',attempts=attempts+1,lease_until=now()+interval '60 seconds'
	  FROM due WHERE n.id=due.id RETURNING n.id,n.channel,n.payload||jsonb_build_object('notificationId',n.id),n.attempts`).Scan(&id, &channel, &payload, &attempt)
	if err != nil {
		// pgx returns its no-rows sentinel when the queue is empty.
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	sendErr := sendAlert(sendCtx, destinations, channel, payload)
	cancel()
	state := "sent"
	if sendErr != nil {
		state = "pending"
		if attempt >= 5 {
			state = "failed"
		}
	}
	// The attempt guard prevents an expired lease from overwriting a later delivery.
	_, err = pool.Exec(ctx, `UPDATE incident_notifications SET state=$3,lease_until=NULL,
	  sent_at=CASE WHEN $3='sent' THEN now() ELSE NULL END,
	  available_at=now()+least(300,power(2,$2)::int*5)*interval '1 second'
	  WHERE id=$1 AND attempts=$2 AND state='sending'`, id, attempt, state)
	return true, err
}

func sendAlert(ctx context.Context, d alertDestinations, channel string, payload []byte) error {
	kind, name, ok := strings.Cut(channel, ":")
	if !ok || name == "" {
		return errors.New("invalid channel")
	}
	switch kind {
	case "webhook":
		endpoint, ok := d.Webhooks[name]
		if !ok {
			return errors.New("unknown webhook")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return errors.New("webhook rejected delivery")
		}
		return nil
	case "email":
		recipients, ok := d.Emails[name]
		if !ok || len(recipients) == 0 {
			return errors.New("unknown email destination")
		}
		return sendAlertEmail(ctx, d, recipients, payload)
	default:
		return errors.New("unknown channel")
	}
}

func sendAlertEmail(ctx context.Context, d alertDestinations, recipients []string, payload []byte) error {
	host, _, err := net.SplitHostPort(d.SMTPAddress)
	if err != nil || host == "" || strings.ContainsAny(d.SMTPFrom, "\r\n") {
		return errors.New("invalid SMTP configuration")
	}
	if _, err = mail.ParseAddress(d.SMTPFrom); err != nil {
		return errors.New("invalid SMTP sender")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", d.SMTPAddress)
	if err != nil {
		return err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer client.Close()
	if err = client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
		return err
	}
	if d.SMTPUsername != "" {
		if err = client.Auth(smtp.PlainAuth("", d.SMTPUsername, d.SMTPPassword, host)); err != nil {
			return err
		}
	}
	from, _ := mail.ParseAddress(d.SMTPFrom)
	if err = client.Mail(from.Address); err != nil {
		return err
	}
	for _, recipient := range recipients {
		addr, err := mail.ParseAddress(recipient)
		if err != nil {
			return err
		}
		if err = client.Rcpt(addr.Address); err != nil {
			return err
		}
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	message := "From: " + from.String() + "\r\nTo: " + strings.Join(recipients, ", ") + "\r\nSubject: PermitSignal incident alert\r\nContent-Type: application/json; charset=utf-8\r\n\r\n" + string(payload) + "\r\n"
	if _, err = io.WriteString(writer, message); err != nil {
		_ = writer.Close()
		return err
	}
	if err = writer.Close(); err != nil {
		return err
	}
	_ = client.Quit()
	return nil
}
