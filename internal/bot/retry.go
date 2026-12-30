package bot

import (
	"errors"
	"log/slog"
	"syscall"
	"time"

	tele "gopkg.in/telebot.v4"
)

// spamChatMember один раз повторяет чтение роли после сброса соединения.
// Повторять так же действия модерации нельзя: Telegram мог уже их выполнить.
func spamChatMember(api tele.API, chat *tele.Chat, user *tele.User) (*tele.ChatMember, error) {
	member, err := api.ChatMemberOf(chat, user)
	if errors.Is(err, syscall.ECONNRESET) {
		return api.ChatMemberOf(chat, user)
	}
	return member, err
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
