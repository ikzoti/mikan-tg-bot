package plus

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"mikanbot/internal/guard"
)

// EmojiItem is a named custom Telegram emoji stored in the admin's library for easy picking.
type EmojiItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Char string `json:"char,omitempty"`
}

// SystemScreenMediaKeys maps each system screen key to its template text key in Settings.Texts.
var SystemScreenMediaKeys = map[string]string{
	"sub":      "sub.screen",
	"sub_many": "sub.screen_many",
	"subs":     "subs.screen",
	"connect":  "connect.screen",
	"devices":  "devices.screen",
	"shop":     "shop.list",
	"tariff":   "shop.tariff",
	"traffic":  "traffic.screen",
	"device":   "device.screen",
}

// Settings are saved as one JSON value in the panel KV store (key "settings").
type Settings struct {
	Look        Look              `json:"look"`
	Guard       guard.Config      `json:"guard"`
	Texts             map[string]string `json:"texts"`
	ScreenMedia       map[string]Media  `json:"screen_media,omitempty"`
	SubsInSub         bool              `json:"subs_in_sub,omitempty"`
	HideBuyDeviceSub  bool              `json:"hide_buy_device_sub,omitempty"`
	HideBuyDeviceDevs bool              `json:"hide_buy_device_devs,omitempty"`
	TestChat          int64             `json:"test_chat,omitempty"`
	Saved             int64             `json:"saved"`
}

// Look controls button icons/colours, inline emoji replacements, and the emoji library.
type Look struct {
	On         bool              `json:"on"`
	Icons      map[string]Icon   `json:"icons"`
	Emoji      map[string]string `json:"emoji"`
	Library    []EmojiItem       `json:"library,omitempty"`
	StripEmoji bool              `json:"strip_emoji"`
}

// TextEntry describes an editable built-in string or screen template for the UI.
type TextEntry struct {
	Key     string `json:"key"`
	Group   string `json:"group"`
	Title   string `json:"title"`
	Default string `json:"default"`
	Vars    string `json:"vars,omitempty"`
	Hint    string `json:"hint,omitempty"`
	Base    string `json:"base,omitempty"`
}

// Icon sets a custom emoji and Telegram button colour.
type Icon struct {
	ID    string `json:"id"`
	Style string `json:"style"`
}

// Styles supported by Telegram Bot API.
var Styles = []string{"", "primary", "success", "danger"}

// Button is a system button that can be styled globally in "Оформление и тексты".
type Button struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Hint string `json:"hint,omitempty"`
	Off  bool   `json:"off,omitempty"`
}

var Buttons = []Button{
	bt("sub", "Подписка", "системный экран подписки"),
	bt("devices", "Устройства", "список устройств"),
	bt("connect", "Подключить устройство", "ссылка и QR-код"),
	bt("copy", "Скопировать ссылку", "кнопка копирования ссылки на экране подключения"),
	bt("qr", "QR-код", "кнопка QR-кода на экране подключения"),
	bt("renew", "Продлить", "продление подписки"),
	bt("support", "Поддержка", "ссылка поддержки"),
	bt("app", "Страница подписки (Mini App)", "веб-приложение панели"),
	bt("promo", "Промокоды", "поле промокода"),
	bt("subs", "Мои подписки", "переключение подписок"),
	bt("buy", "Купить подписку", "покупка новой подписки"),
	bt("trial", "Пробный период", "активация пробника"),
	bt("free", "Бесплатный тариф", "бесплатный план"),
	bt("tariff", "Тариф в списке", "выбор тарифа"),
	bt("term", "Срок тарифа", "выбор срока"),
	bt("pay", "Способ оплаты (общий)", "выбор провайдера по умолчанию"),
	bt("pay_card", "Оплата картой / СБП", "кнопка оплаты картой или СБП"),
	bt("pay_stars", "Оплата Telegram Stars", "кнопка оплаты звёздами Telegram"),
	bt("pay_crypto", "Оплата криптой", "кнопка оплаты криптовалютой"),
	bt("payurl", "Оплатить", "ссылка оплаты"),
	bt("traffic", "Докупить трафик", "пакеты трафика"),
	bt("buy_device", "Докупить устройство", "дополнительный слот устройства"),
	bt("package", "Пакет трафика", "выбор пакета"),
	bt("newlink", "Новая ссылка", "перевыпуск ссылки"),
	bt("remove", "Убрать из бота", "отвязка подписки от чата"),
	bt("device", "Устройство в списке", "кнопка отвязки устройства"),
	bt("subitem", "Подписка в списке", "выбор подписки"),
	bt("confirm", "Подтвердить", "да / разрешить / отвязать"),
	bt("cancel", "Отмена", "отмена и отказ"),
	bt("back", "Назад", "возврат назад"),
	bt("home", "В меню", "возврат в главное меню"),
	bt("channel", "Канал", "обязательная подписка"),
	bt("check", "Проверить", "проверка подписки на канал"),
}

func bt(key, name, hint string) Button { return Button{Key: key, Name: name, Hint: hint} }

// Default returns a clean starting configuration (universal, zero hardcoded branding).
func Default() Settings {
	return Settings{
		Look: Look{
			On:         false,
			StripEmoji: true,
			Icons:      map[string]Icon{},
			Emoji:      map[string]string{},
			Library:    []EmojiItem{},
		},
		Guard:       guard.DefaultConfig(),
		Texts:       map[string]string{},
		ScreenMedia: map[string]Media{},
	}
}

var (
	emojiID    = regexp.MustCompile(`^[0-9]{5,25}$`)
	maxEmoji   = 150
	maxLibrary = 300
)

// FieldError reports a validation error pinned to a specific UI field.
type FieldError struct{ Field, Message string }

func (e *FieldError) Error() string { return e.Field + ": " + e.Message }

func (s *Settings) Normalize() {
	if s.Look.Icons == nil {
		s.Look.Icons = map[string]Icon{}
	}
	for k, ic := range s.Look.Icons {
		ic.ID = strings.TrimSpace(ic.ID)
		ic.Style = strings.TrimSpace(ic.Style)
		if ic.ID == "" && ic.Style == "" || !validKey(k) {
			delete(s.Look.Icons, k)
			continue
		}
		s.Look.Icons[k] = ic
	}
	if s.Look.Emoji == nil {
		s.Look.Emoji = map[string]string{}
	}
	cleanEmoji := make(map[string]string, len(s.Look.Emoji))
	keys := make([]string, 0, len(s.Look.Emoji))
	for e := range s.Look.Emoji {
		keys = append(keys, e)
	}
	slices.Sort(keys)
	for _, e := range keys {
		id2 := strings.TrimSpace(s.Look.Emoji[e])
		e2 := strings.TrimSuffix(strings.TrimSpace(e), "\uFE0F")
		if e2 != "" && id2 != "" {
			cleanEmoji[e2] = id2
		}
	}
	s.Look.Emoji = cleanEmoji
	lib := make([]EmojiItem, 0, len(s.Look.Library))
	seenLib := map[string]bool{}
	for _, it := range s.Look.Library {
		it.ID = strings.TrimSpace(it.ID)
		it.Name = strings.TrimSpace(it.Name)
		it.Char = strings.TrimSpace(it.Char)
		if it.ID == "" || seenLib[it.ID] {
			continue
		}
		if it.Name == "" {
			it.Name = it.ID
		}
		seenLib[it.ID] = true
		lib = append(lib, it)
	}
	s.Look.Library = lib

	// Keep default Enabled=true when unmarshaling legacy settings without a Guard block.
	if s.Guard == (guard.Config{}) {
		s.Guard = guard.DefaultConfig()
	} else {
		s.Guard.Normalize()
	}

	if s.Texts == nil {
		s.Texts = map[string]string{}
	}
	for k, v := range s.Texts {
		v = strings.TrimRight(strings.ReplaceAll(v, "\r\n", "\n"), " \t\n")
		if strings.TrimSpace(v) == "" {
			delete(s.Texts, k)
			continue
		}
		s.Texts[k] = v
	}
	if s.ScreenMedia == nil {
		s.ScreenMedia = map[string]Media{}
	}
	for k, m := range s.ScreenMedia {
		if _, ok := SystemScreenMediaKeys[k]; !ok {
			delete(s.ScreenMedia, k)
			continue
		}
		nm := m.normalized()
		if nm == nil {
			delete(s.ScreenMedia, k)
			continue
		}
		s.ScreenMedia[k] = *nm
	}
}

func (s *Settings) Valid() error {
	for k, ic := range s.Look.Icons {
		if !validKey(k) {
			return &FieldError{"look.icons", "неизвестная кнопка " + k}
		}
		if ic.ID != "" && !emojiID.MatchString(ic.ID) {
			return &FieldError{"look.icons." + k, "ID эмодзи должен состоять из 5–25 цифр"}
		}
		if !slices.Contains(Styles, ic.Style) {
			return &FieldError{"look.icons." + k, "допустимые цвета: обычный, primary, success, danger"}
		}
	}
	if len(s.Look.Emoji) > maxEmoji {
		return &FieldError{"look.emoji", fmt.Sprintf("не больше %d замен эмодзи", maxEmoji)}
	}
	for e, id := range s.Look.Emoji {
		if utf8.RuneCountInString(e) > 8 || strings.ContainsAny(e, "<>&\"' \t\n") || isPlainText(e) {
			return &FieldError{"look.emoji", "заменять можно только эмодзи, не буквы и цифры: " + e}
		}
		if !emojiID.MatchString(id) {
			return &FieldError{"look.emoji", "ID эмодзи для " + e + " должен состоять из 5–25 цифр"}
		}
	}
	if len(s.Look.Library) > maxLibrary {
		return &FieldError{"look.library", fmt.Sprintf("в библиотеке не больше %d эмодзи", maxLibrary)}
	}
	for i, it := range s.Look.Library {
		if !emojiID.MatchString(it.ID) {
			return &FieldError{fmt.Sprintf("look.library.%d.id", i), "ID эмодзи должен состоять из 5–25 цифр"}
		}
		if utf8.RuneCountInString(it.Name) > 48 {
			return &FieldError{fmt.Sprintf("look.library.%d.name", i), "название эмодзи — до 48 символов"}
		}
		if utf8.RuneCountInString(it.Char) > 8 {
			return &FieldError{fmt.Sprintf("look.library.%d.char", i), "символ эмодзи — до 8 символов"}
		}
	}
	for k, m := range s.ScreenMedia {
		tplKey, ok := SystemScreenMediaKeys[k]
		if !ok {
			return &FieldError{"screen_media." + k, "неизвестный системный экран " + k}
		}
		txt := s.Texts[tplKey]
		if k == "sub_many" && txt == "" {
			txt = s.Texts["sub.screen"]
		}
		mm := m
		if err := mm.valid("screen_media."+k, txt); err != nil {
			return err
		}
	}
	if s.TestChat < 0 {
		return &FieldError{"test_chat", "Telegram ID должен быть положительным числом"}
	}
	return nil
}

func validKey(k string) bool {
	if strings.HasPrefix(k, "btn:") || strings.HasPrefix(k, "page:") {
		id := k[strings.IndexByte(k, ':')+1:]
		return id != "" && len(id) <= 16 && !strings.ContainsAny(id, ": ")
	}
	return slices.ContainsFunc(Buttons, func(b Button) bool { return b.Key == k })
}

func isPlainText(s string) bool {
	for _, r := range s {
		if r < 0x80 || (r >= 0x400 && r <= 0x4FF) {
			return true
		}
	}
	return false
}
