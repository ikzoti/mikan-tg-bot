package plus

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const autoKey = "auto"

// Auto holds webhook reactions, time-based automation rules, and overrides of built-in notices.
type Auto struct {
	Hooks   map[string]Hook    `json:"hooks,omitempty"`
	Rules   []Rule             `json:"rules"`
	Builtin map[string]Builtin `json:"builtin,omitempty"`
	Saved   int64              `json:"saved"`
}

type Builtin struct {
	Mode    string  `json:"mode"` // "" standard, "own" custom, "off" disabled
	Message Message `json:"message"`
}

type Rule struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	On      bool     `json:"on"`
	Trigger string   `json:"trigger"`
	Delay   int64    `json:"delay"`
	Days    int      `json:"days,omitempty"`
	First   bool     `json:"first,omitempty"`
	Replace bool     `json:"replace,omitempty"`
	Tariffs []string `json:"tariffs,omitempty"`
	Message Message  `json:"message"`
	Created int64    `json:"created"`
}

type Message struct {
	Media *Media     `json:"media,omitempty"`
	Text  string     `json:"text"`
	Photo string     `json:"photo,omitempty"`
	Rows  [][]Action `json:"rows"`
}

type Trigger struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Hint   string `json:"hint"`
	Notice bool   `json:"notice,omitempty"`
	Sub    bool   `json:"sub,omitempty"`
}

var Triggers = []Trigger{
	{Key: "start", Name: "Первый запуск бота", Hint: "через заданное время после первого /start"},
	{Key: "no_sub", Name: "Не оформил подписку", Hint: "через заданное время после первого /start, если подписки так и нет"},
	{Key: "paid", Name: "Оплата", Hint: "после оплаты подписки или продления", Sub: true},
	{Key: "before_end", Name: "До конца подписки", Hint: "за заданное время до конца подписки — срок считает сам бот", Sub: true},
	{Key: "after_end", Name: "После конца подписки", Hint: "через заданное время после конца, если не продлил", Sub: true},
	{Key: "expiring", Name: "Напоминание панели о конце", Hint: "когда панель напоминает за 3 дня или 1 день", Notice: true, Sub: true},
	{Key: "expired", Name: "Подписка закончилась (по панели)", Hint: "в день окончания по событию панели", Notice: true, Sub: true},
	{Key: "traffic_90", Name: "Трафик на исходе (90%)", Hint: "израсходовано 90% трафика", Notice: true, Sub: true},
	{Key: "traffic_100", Name: "Трафик закончился (100%)", Hint: "израсходован весь трафик", Notice: true, Sub: true},
}

func TriggerOf(key string) (Trigger, bool) {
	i := slices.IndexFunc(Triggers, func(t Trigger) bool { return t.Key == key })
	if i < 0 {
		return Trigger{}, false
	}
	return Triggers[i], true
}

type BuiltinMsg struct {
	Key   string `json:"key"`
	Group string `json:"group"`
	Name  string `json:"name"`
	Hint  string `json:"hint"`
	Vars  string `json:"vars"`
	Panel bool   `json:"panel,omitempty"`
}

const (
	varsPaid   = "{name} {tariff} {amount} {until} {days} {link} {first_name} {brand}"
	varsRefund = "{name} {tariff} {amount} {until} {first_name} {brand}"
	varsSub    = "{name} {tariff} {until} {days} {traffic} {left} {link} {first_name} {brand}"
)

var Builtins = []BuiltinMsg{
	{Key: "paid_new", Group: "Оплата", Name: "Новая подписка оплачена", Hint: "сразу после оплаты новой подписки", Vars: varsPaid},
	{Key: "paid_renew", Group: "Оплата", Name: "Продление оплачено", Hint: "сразу после оплаты продления", Vars: varsPaid},
	{Key: "paid_package", Group: "Оплата", Name: "Пакет трафика оплачен", Hint: "после оплаты пакета; {tariff} — название пакета", Vars: varsPaid},
	{Key: "paid_device", Group: "Оплата", Name: "Устройство докуплено", Hint: "после оплаты дополнительного устройства", Vars: varsPaid},
	{Key: "refunded_new", Group: "Возврат", Name: "Возврат новой подписки", Hint: "подписка отключена", Vars: varsRefund},
	{Key: "refunded_renew", Group: "Возврат", Name: "Возврат продления", Hint: "срок подписки уменьшен", Vars: varsRefund},
	{Key: "refunded_package", Group: "Возврат", Name: "Возврат пакета трафика", Hint: "{tariff} — название пакета", Vars: varsRefund},
	{Key: "refunded_device", Group: "Возврат", Name: "Возврат за устройство", Hint: "лимит устройств уменьшен", Vars: varsRefund},
	{Key: "refunded_gone", Group: "Возврат", Name: "Возврат, подписки уже нет", Hint: "подписку удалили до возврата", Vars: "{tariff} {amount} {first_name} {brand}"},
	{Key: "trial_not_given", Group: "Возврат", Name: "Пробный период не выдан", Hint: "оплатил пробный повторно; возврат вручную", Vars: "{amount} {first_name} {brand}"},
	{Key: "expire_3d", Group: "Напоминания панели", Name: "Скоро конец: за 3 дня", Hint: "напоминание панели за 3 дня", Vars: varsSub, Panel: true},
	{Key: "expire_1d", Group: "Напоминания панели", Name: "Скоро конец: за 1 день", Hint: "напоминание панели за 1 день", Vars: varsSub, Panel: true},
	{Key: "expired", Group: "Напоминания панели", Name: "Подписка закончилась", Hint: "в день окончания", Vars: varsSub, Panel: true},
	{Key: "traffic_90", Group: "Напоминания панели", Name: "Трафик на исходе", Hint: "израсходовано 90%", Vars: varsSub, Panel: true},
	{Key: "traffic_100", Group: "Напоминания панели", Name: "Трафик закончился", Hint: "израсходован весь трафик", Vars: varsSub, Panel: true},
}

func BuiltinOf(key string) (BuiltinMsg, bool) {
	i := slices.IndexFunc(Builtins, func(b BuiltinMsg) bool { return b.Key == key })
	if i < 0 {
		return BuiltinMsg{}, false
	}
	return Builtins[i], true
}

const (
	MaxRules   = 30
	MaxDelay   = 60 * 24 * 60 // 60 days in minutes
	MaxMessage = 4000
)

var ruleID = regexp.MustCompile(`^[a-z0-9]{1,12}$`)

func DefaultAuto() Auto { return Auto{Rules: []Rule{}} }

func (a *Auto) Normalize() {
	for k, h := range a.Hooks {
		h.Message.Normalize()
		a.Hooks[k] = h
	}
	if a.Rules == nil {
		a.Rules = []Rule{}
	}
	for k, b := range a.Builtin {
		b.Message.Normalize()
		if _, ok := BuiltinOf(k); !ok || b.Mode == "" {
			delete(a.Builtin, k)
			continue
		}
		a.Builtin[k] = b
	}
	if len(a.Builtin) == 0 {
		a.Builtin = nil
	}
	for i := range a.Rules {
		r := &a.Rules[i]
		r.ID = strings.TrimSpace(r.ID)
		r.Name = strings.TrimSpace(r.Name)
		r.Trigger = strings.TrimSpace(r.Trigger)
		r.Message.Normalize()
		var tariffs []string
		for _, t := range r.Tariffs {
			if t = strings.TrimSpace(t); t != "" && !slices.Contains(tariffs, t) {
				tariffs = append(tariffs, t)
			}
		}
		r.Tariffs = tariffs
		if tr, ok := TriggerOf(r.Trigger); ok && !tr.Sub {
			r.Tariffs = nil
		}
		if r.Trigger != "expiring" {
			r.Days = 0
		}
		if r.Trigger != "paid" {
			r.First = false
		}
		if t, ok := TriggerOf(r.Trigger); ok && !t.Notice {
			r.Replace = false
		}
	}
}

func (m *Message) Normalize() {
	m.Text = strings.TrimSpace(m.Text)
	m.Photo = strings.TrimSpace(m.Photo)
	m.Media = m.Media.normalized()
	m.Rows = normRows(m.Rows)
}

func (a *Auto) Valid() error {
	for typ, h := range a.Hooks {
		if h.On && strings.HasPrefix(typ, "node.") && h.Chat == 0 {
			return &FieldError{"hooks." + typ + ".chat", "для события узла нужен Telegram ID чата"}
		}
		if !slices.Contains(HookTypes, typ) || h.Chat < -(1<<52) || h.Chat > 1<<52 {
			return &FieldError{"hooks", "проверьте событие и Telegram ID получателя"}
		}
		if h.On || h.Message.Text != "" || h.Message.Media != nil || h.Message.Photo != "" {
			if err := h.Message.Valid("hooks."+typ, typ); err != nil {
				return err
			}
		}
	}
	if len(a.Rules) > MaxRules {
		return &FieldError{"rules", fmt.Sprintf("автоцепочек не больше %d", MaxRules)}
	}
	for k, b := range a.Builtin {
		m, _ := BuiltinOf(k)
		switch b.Mode {
		case "off":
		case "own":
			if err := b.Message.Valid("builtin."+k+".message", "сообщение «"+m.Name+"»"); err != nil {
				return err
			}
		default:
			return &FieldError{"builtin." + k + ".mode", "сообщение «" + m.Name + "»: стандартное, своё или выключено"}
		}
	}
	ids := map[string]bool{}
	for i, r := range a.Rules {
		f := fmt.Sprintf("rules.%d", i)
		if len(r.Tariffs) > 20 {
			return &FieldError{f + ".tariffs", "не больше 20 тарифов в условии"}
		}
		where := "автосообщение «" + cmpOr(r.Name, r.ID) + "»"
		switch {
		case !ruleID.MatchString(r.ID):
			return &FieldError{f + ".id", "некорректный ID автосообщения"}
		case ids[r.ID]:
			return &FieldError{f + ".id", "дублирующийся ID автосообщения"}
		case utf8.RuneCountInString(r.Name) > maxName:
			return &FieldError{f + ".name", fmt.Sprintf("название — до %d символов", maxName)}
		case r.Delay < 0 || r.Delay > MaxDelay:
			return &FieldError{f + ".delay", where + ": задержка — от 0 до 60 дней"}
		case r.Days != 0 && r.Days != 1 && r.Days != 3:
			return &FieldError{f + ".days", where + ": допустимо 3 дня, 1 день или оба"}
		}
		if _, ok := TriggerOf(r.Trigger); !ok {
			return &FieldError{f + ".trigger", where + ": выберите событие-триггер"}
		}
		if err := r.Message.Valid(f+".message", where); err != nil {
			return err
		}
		ids[r.ID] = true
	}
	return nil
}

func (m *Message) Valid(field, where string) error {
	if m.Media != nil && m.Photo != "" {
		return &FieldError{field, "выберите одно вложение"}
	}
	if err := m.Media.valid(field, m.Text); err != nil {
		return err
	}
	n := utf8.RuneCountInString(m.Text)
	switch {
	case m.Text == "" && m.Photo == "" && m.Media == nil:
		return &FieldError{field + ".text", where + ": нужен текст или вложение"}
	case m.Photo != "" && !httpsURL(m.Photo):
		return &FieldError{field + ".photo", where + ": адрес картинки должен начинаться с https://"}
	case m.Photo != "" && n > MaxPhotoText:
		return &FieldError{field + ".text", fmt.Sprintf("%s: подпись под картинкой — до %d символов", where, MaxPhotoText)}
	case n > MaxMessage:
		return &FieldError{field + ".text", fmt.Sprintf("%s: текст — до %d символов", where, MaxMessage)}
	}
	return validRows(field+".rows", m.Rows, nil, where)
}

func httpsURL(s string) bool {
	if len(s) > 1024 || strings.ContainsAny(s, " \r\n\t") {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}

func (a *Auto) Rule(id string) (Rule, bool) {
	for _, r := range a.Rules {
		if r.ID == id {
			return r, true
		}
	}
	return Rule{}, false
}

type Media struct {
	Kind   string `json:"kind"`
	Source string `json:"source"`
}

var fileID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,512}$`)

func (m *Media) normalized() *Media {
	if m == nil {
		return nil
	}
	k, s := strings.TrimSpace(m.Kind), strings.TrimSpace(m.Source)
	if k == "" && s == "" {
		return nil
	}
	return &Media{Kind: k, Source: s}
}

func (m *Media) valid(field, text string) error {
	if m == nil {
		return nil
	}
	if !slices.Contains([]string{"photo", "animation", "video", "document"}, m.Kind) || !(fileID.MatchString(m.Source) || httpsURL(m.Source)) {
		return &FieldError{field + ".media", "укажите тип вложения и HTTPS-адрес или file_id Telegram"}
	}
	if utf8.RuneCountInString(text) > MaxPhotoText {
		return &FieldError{field + ".text", "подпись вложения — до 1000 символов"}
	}
	return nil
}

func (m Message) Attachment() *Media {
	if m.Media != nil {
		return m.Media
	}
	if m.Photo != "" {
		return &Media{Kind: "photo", Source: m.Photo}
	}
	return nil
}

type Hook struct {
	On      bool    `json:"on"`
	Chat    int64   `json:"chat,omitempty"`
	Message Message `json:"message"`
}

var HookTypes = []string{
	"payment.paid", "payment.refunded",
	"user.created", "user.granted", "user.expiring", "user.expired", "user.started", "user.switched", "user.removed",
	"traffic.90", "traffic.100",
	"trial.started", "trial.not_given",
	"device.bound", "device.unbound",
	"node.down", "node.up",
	"balance.topup",
}
