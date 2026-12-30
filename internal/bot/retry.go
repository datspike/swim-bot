package bot

import (
	"errors"
	"log/slog"
	"syscall"
	"time"

	tele "gopkg.in/telebot.v4"
)

const adminTTL = 5 * time.Minute

type adminKey struct{ chat, user int64 }
type cachedAdmin struct {
	role  tele.MemberStatus
	until time.Time
}

// spamRole кэширует только защиту админов. Отсутствие в кэше не исключает
// недавнего повышения, поэтому перед санкцией нужна свежая проверка.
func (b *Bot) spamRole(api tele.API, chat *tele.Chat, user *tele.User) (tele.MemberStatus, error) {
	key := adminKey{chat.ID, user.ID}
	v, _ := b.spamAdmins.Load(key)
	if entry, ok := v.(cachedAdmin); ok && b.activeScheduler().Now().Before(entry.until) {
		return entry.role, nil
	}

	member, err := api.ChatMemberOf(chat, user)
	if errors.Is(err, syscall.ECONNRESET) && !user.IsBot {
		// В списке могут отсутствовать боты, поэтому используем его только для людей.
		admins, listErr := api.AdminsOf(chat)
		if listErr != nil {
			return "", listErr
		}
		if len(admins) == 0 {
			return "", err
		}
		role := tele.Member
		for i := range admins {
			admin := &admins[i]
			if admin.User == nil || admin.User.ID == 0 || !isChatAdmin(admin.Role) {
				return "", err
			}
			b.cacheAdmin(adminKey{chat.ID, admin.User.ID}, admin.Role)
			if admin.User.ID == user.ID {
				role = admin.Role
			}
		}
		return role, nil
	}
	if errors.Is(err, syscall.ECONNRESET) {
		member, err = api.ChatMemberOf(chat, user)
	}
	if err != nil {
		return "", err
	}
	if member == nil || member.Role == "" {
		return "", errors.New("нет роли участника в ответе Telegram")
	}
	if isChatAdmin(member.Role) {
		b.cacheAdmin(key, member.Role)
	}
	return member.Role, nil
}

func (b *Bot) cacheAdmin(key adminKey, role tele.MemberStatus) {
	clock := b.activeScheduler()
	entry := cachedAdmin{role, clock.Now().Add(adminTTL)}
	b.spamAdmins.Store(key, entry)
	clock.AfterFunc(adminTTL, func() { b.spamAdmins.CompareAndDelete(key, entry) })
}

// withRetry повторяет fn при получении tele.FloodError, ожидая RetryAfter секунд.
// При других ошибках возвращает сразу.
func withRetry(fn func() error, logger *slog.Logger) error {
	for {
		err := fn()
		if err == nil {
			return nil
		}
		var flood tele.FloodError
		if errors.As(err, &flood) {
			wait := time.Duration(flood.RetryAfter) * time.Second
			logger.Warn("Telegram FloodError, ожидание",
				"retry_after_sec", flood.RetryAfter,
			)
			time.Sleep(wait)
			continue
		}
		return err
	}
}
