package telegram

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/go-telegram/bot"

	"github.com/permgps/herdr-telegram-agents/internal/domain"
)

// Only a retryable failure the queue gave up on carries domain.ErrTransient,
// with the original error still in the chain; final failures, guard
// rejections and one-shot calls never do.
func TestQueueMarksOnlyExhaustedRetryableFailuresTransient(t *testing.T) {
	server := errors.New("error response from telegram for method editForumTopic, 502 Bad Gateway")
	tooMany := &bot.TooManyRequestsError{Message: "too many requests", RetryAfter: 11}
	bad := fmt.Errorf("%w, Bad Request: TOPIC_NOT_MODIFIED", bot.ErrorBadRequest)
	refused := errors.New("grant revoked")
	for _, tc := range []struct {
		name      string
		call      func(q *Queue) error
		original  error
		transient bool
	}{
		{"5xx after every retry", func(q *Queue) error {
			return q.Do(context.Background(), func(context.Context) error { return server })
		}, server, true},
		{"429 above max wait", func(q *Queue) error {
			return q.Do(context.Background(), func(context.Context) error { return tooMany })
		}, tooMany, true},
		{"bad request", func(q *Queue) error {
			return q.Do(context.Background(), func(context.Context) error { return bad })
		}, bot.ErrorBadRequest, false},
		{"forbidden", func(q *Queue) error {
			return q.Do(context.Background(), func(context.Context) error { return domain.ErrForbidden })
		}, domain.ErrForbidden, false},
		{"guard rejection", func(q *Queue) error {
			guard := domain.DispatchGuard(func(context.Context) (context.Context, context.CancelFunc, error) { return nil, nil, refused })
			return q.DoGuard(context.Background(), guard, func(context.Context) error { return server })
		}, refused, false},
		{"one-shot call", func(q *Queue) error {
			return q.DoOnceGuard(context.Background(), nil, func(context.Context) error { return server })
		}, server, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, _, _ := startQueue(t, QueueConfig{MaxWait: 10 * time.Second})
			err := tc.call(q)
			if !errors.Is(err, tc.original) {
				t.Fatalf("err = %v, want the original error in the chain", err)
			}
			if got := errors.Is(err, domain.ErrTransient); got != tc.transient {
				t.Fatalf("transient = %v, want %v (err %v)", got, tc.transient, err)
			}
		})
	}
	var limited *bot.TooManyRequestsError
	q, _, _ := startQueue(t, QueueConfig{MaxWait: 10 * time.Second})
	if err := q.Do(context.Background(), func(context.Context) error { return tooMany }); !errors.As(err, &limited) || limited.RetryAfter != 11 {
		t.Fatalf("errors.As lost the 429 behind ErrTransient: %v", err)
	}
}
