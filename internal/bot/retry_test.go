package bot

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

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
				if calls > tt.wantCalls || !strings.HasSuffix(req.URL.Path, []string{"/getChatMember", "/getChatAdministrators"}[calls-1]) {
					t.Fatalf("неожиданный запрос №%d", calls)
				}
				if err := []error{tt.first, tt.second}[calls-1]; err != nil {
					return nil, err
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":[{"user":{"id":1},"status":"administrator"}]}`))}, nil
			})
			api, err := tele.NewBot(tele.Settings{Offline: true, Token: "123:test", Client: &http.Client{Transport: transport}})
			if err != nil {
				t.Fatal(err)
			}
			role, err := new(Bot).spamRole(api, &tele.Chat{ID: -100}, &tele.User{ID: 1})
			if calls != tt.wantCalls || !errors.Is(err, tt.wantErr) {
				t.Fatalf("запросов: %d, ошибка: %v", calls, err)
			}
			if err == nil && !isChatAdmin(role) {
				t.Fatal("не распознана роль администратора")
			}
		})
	}
}

type roleAPI struct {
	tele.API
	calls int
	role  tele.MemberStatus
}

func (a *roleAPI) ChatMemberOf(_, _ tele.Recipient) (*tele.ChatMember, error) {
	a.calls++
	return &tele.ChatMember{Role: a.role}, nil
}

type resetAPI struct {
	tele.API
	admins []tele.ChatMember
	calls  int
}

func (a *resetAPI) ChatMemberOf(_, _ tele.Recipient) (*tele.ChatMember, error) {
	a.calls++
	return nil, syscall.ECONNRESET
}

func (a *resetAPI) AdminsOf(*tele.Chat) ([]tele.ChatMember, error) {
	return a.admins, nil
}

func TestSpamRoleAfterReset(t *testing.T) {
	b := new(Bot)
	api := new(resetAPI)
	chat := &tele.Chat{ID: -1}
	user := &tele.User{ID: 1}
	if _, err := b.spamRole(api, chat, user); err == nil {
		t.Fatal("пустой список не подтверждает роль")
	}
	admin := &tele.User{ID: 2}
	api.admins = []tele.ChatMember{{User: admin, Role: tele.Creator}}
	if role, err := b.spamRole(api, chat, user); err != nil || role != tele.Member {
		t.Fatalf("участник: %s %v", role, err)
	}
	if role, err := b.spamRole(api, chat, admin); err != nil || role != tele.Creator || api.calls != 2 {
		t.Fatalf("админ из кэша: %s %v, запросов %d", role, err, api.calls)
	}
}

func TestSpamRoleCache(t *testing.T) {
	clock := &recordingScheduler{now: time.Now()}
	b := &Bot{scheduler: clock}
	api := &roleAPI{role: tele.Member}
	check := func(chat, user int64, want tele.MemberStatus, calls int) {
		t.Helper()
		got, err := b.spamRole(api, &tele.Chat{ID: chat}, &tele.User{ID: user})
		if err != nil || got != want || api.calls != calls {
			t.Fatalf("роль %s, запросов %d, ошибка %v", got, api.calls, err)
		}
	}
	check(-1, 1, tele.Member, 1)
	api.role = tele.Creator
	check(-1, 1, tele.Creator, 2)
	api.role = tele.Member
	check(-1, 1, tele.Creator, 2)
	check(-2, 1, tele.Member, 3)
	check(-1, 2, tele.Member, 4)
	clock.now = clock.now.Add(adminTTL)
	check(-1, 1, tele.Member, 5)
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
