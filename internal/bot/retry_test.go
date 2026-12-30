package bot

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"syscall"
	"testing"

	tele "gopkg.in/telebot.v4"
)

type memberTransport func(*http.Request) (*http.Response, error)

func (f memberTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestSpamChatMember(t *testing.T) {
	for _, tt := range []struct {
		name          string
		first, second error
		wantCalls     int
		wantErr       error
	}{
		{"reset then admin", syscall.ECONNRESET, nil, 2, nil},
		{"persistent reset", syscall.ECONNRESET, syscall.ECONNRESET, 2, syscall.ECONNRESET},
		{"permanent error", syscall.EACCES, nil, 1, syscall.EACCES},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			transport := memberTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if !strings.HasSuffix(req.URL.Path, "/getChatMember") || calls > tt.wantCalls {
					t.Fatalf("неожиданный запрос №%d", calls)
				}
				if err := []error{tt.first, tt.second}[calls-1]; err != nil {
					return nil, err
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"status":"administrator"}}`))}, nil
			})
			api, err := tele.NewBot(tele.Settings{Offline: true, Token: "123:test", Client: &http.Client{Transport: transport}})
			if err != nil {
				t.Fatal(err)
			}
			member, err := spamChatMember(api, &tele.Chat{ID: -100}, &tele.User{ID: 1})
			if calls != tt.wantCalls || !errors.Is(err, tt.wantErr) {
				t.Fatalf("запросов: %d, ошибка: %v", calls, err)
			}
			if err == nil && (member == nil || !isChatAdmin(member.Role)) {
				t.Fatal("не распознана роль администратора")
			}
		})
	}
}

func TestWithRetry_ImmediateSuccess(t *testing.T) {
	logger := slog.Default()
	calls := 0

	err := withRetry(func() error {
		calls++
		return nil
	}, logger)

	if err != nil {
		t.Errorf("ожидалось nil, получено %v", err)
	}
	if calls != 1 {
		t.Errorf("ожидался 1 вызов, получено %d", calls)
	}
}

func TestWithRetry_NonFloodError(t *testing.T) {
	logger := slog.Default()
	calls := 0
	expectedErr := errors.New("some error")

	err := withRetry(func() error {
		calls++
		return expectedErr
	}, logger)

	if !errors.Is(err, expectedErr) {
		t.Errorf("ожидалась ошибка %v, получено %v", expectedErr, err)
	}
	if calls != 1 {
		t.Errorf("ожидался 1 вызов (без повторов), получено %d", calls)
	}
}

func TestWithRetry_FloodRetry(t *testing.T) {
	logger := slog.Default()
	calls := 0

	err := withRetry(func() error {
		calls++
		if calls == 1 {
			// RetryAfter=0 чтобы тест не ждал
			return tele.FloodError{RetryAfter: 0}
		}
		return nil
	}, logger)

	if err != nil {
		t.Errorf("ожидалось nil, получено %v", err)
	}
	if calls != 2 {
		t.Errorf("ожидалось 2 вызова, получено %d", calls)
	}
}
