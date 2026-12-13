package plus

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"mikanbot/internal/tgate"
)

const menuKey = "menu"

// Menu is the unified screen tree configured by the admin.
type Menu struct {
	On      bool     `json:"on"`
	Main    string   `json:"main"`
	Expired string   `json:"expired,omitempty"`
	Welcome string   `json:"welcome"`
	Screens []Screen `json:"screens"`
	Saved   int64    `json:"saved"`
}

// Screen is one screen of the menu tree.
// Optional TextMany / MediaMany override Text / Media when the subscriber has 2+ subscriptions.
type Screen struct {
	Media     *Media     `json:"media,omitempty"`
	MediaMany *Media     `json:"media_many,omitempty"`
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Text      string     `json:"text"`
	TextMany  string     `json:"text_many,omitempty"`
	Rows      [][]Action `json:"rows"`
	Back      bool       `json:"back"`
}

// Action is one inline button on a menu screen, notification, or broadcast.
type Action struct {
	Status    string   `json:"status,omitempty"`
	Subs      string   `json:"subs,omitempty"` // "", "one" (1 sub), "many" (2+ subs)
	Tariffs   []string `json:"tariffs,omitempty"`
	Label     string   `json:"label"`
	LabelMany string   `json:"label_many,omitempty"` // optional alternate label when subscriber has 2+ subscriptions
	Do        string   `json:"do"`
	To        string   `json:"to,omitempty"`
	URL       string   `json:"url,omitempty"`
	Icon      string   `json:"icon,omitempty"`
	Style     string   `json:"style,omitempty"`
}

// Doing describes an action a button can perform.
type Doing struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Hint string `json:"hint"`
	Sub  bool   `json:"sub,omitempty"`
}

var Doings = []Doing{
	{Key: "screen", Name: "Открыть раздел", Hint: "переход на другой экран меню"},
	{Key: "menu", Name: "Главное меню", Hint: "вернуться на главный экран"},
	{Key: "sub", Name: "Моя подписка", Hint: "срок, трафик, устройства", Sub: true},
	{Key: "devices", Name: "Устройства", Hint: "список и отвязка устройств", Sub: true},
	{Key: "connect", Name: "Подключить устройство", Hint: "ссылка и QR-код подписки", Sub: true},
	{Key: "copy", Name: "Скопировать ссылку", Hint: "копирование в буфер обмена", Sub: true},
	{Key: "qr", Name: "QR-код подписки", Hint: "картинка QR для другого устройства", Sub: true},
	{Key: "renew", Name: "Продлить / сменить тариф", Hint: "тарифы для продления", Sub: true},
	{Key: "traffic", Name: "Докупить трафик", Hint: "если панель продаёт пакеты", Sub: true},
	{Key: "buy_device", Name: "Докупить устройство", Hint: "если тариф позволяет докупку устройств", Sub: true},
	{Key: "subs", Name: "Мои подписки", Hint: "переключение, если их несколько", Sub: true},
	{Key: "buy", Name: "Купить подписку", Hint: "покупка новой подписки"},
	{Key: "trial", Name: "Пробный период", Hint: "показывается, пока доступен"},
	{Key: "free", Name: "Бесплатный тариф", Hint: "если включён в панели"},
	{Key: "support", Name: "Поддержка", Hint: "ссылка поддержки из панели"},
	{Key: "app", Name: "Страница подписки", Hint: "Mini App панели"},
	{Key: "promo", Name: "Промокоды", Hint: "Mini App, раздел промокодов"},
	{Key: "url", Name: "Ссылка", Hint: "https:// или tg://, поддерживает {link} и {tg_id}"},
}

func Does(key string) bool {
	return slices.ContainsFunc(Doings, func(d Doing) bool { return d.Key == key })
}

const (
	MaxScreens   = 60
	MaxRows      = 10
	MaxRowWidth  = 3
	MaxLabel     = 40
	MaxText      = 3500
	MaxPhotoText = 1000
	maxName      = 60
)

var screenID = regexp.MustCompile(`^[a-z0-9]{1,12}$`)

func DefaultMenu() Menu { return Menu{Screens: []Screen{}} }

// StarterMenu returns a starter menu matching the standard official Mikan bot layout
// (exact default texts and buttons from tgbot.Default("ru") and tgbot.welcome).
func StarterMenu() Menu {
	return Menu{
		On:      true,
		Main:    "main",
		Expired: "",
		Welcome: "welcome",
		Screens: []Screen{
			{
				ID:   "main",
				Name: "Главное меню",
				Text: "{brand} · {name}\n\n{state}\n📅 {term}\n📦 {traffic}\n📱 Устройства: {devices}",
				Rows: [][]Action{
					{
						{Label: "📊 Подписка", Do: "sub"},
						{Label: "📱 Устройства", Do: "devices"},
					},
					{{Label: "🔌 Подключить устройство", Do: "connect"}},
					{
						{Label: "💳 Продлить", Do: "renew"},
						{Label: "💬 Поддержка", Do: "support"},
					},
					{{Label: "🌐 Открыть страницу подписки", Do: "app"}},
					{{Label: "🎟 Промокоды", Do: "promo"}},
				},
			},
			{
				ID:   "welcome",
				Name: "Первый экран (без подписки)",
				Text: "Это бот {brand}.\n\nЧтобы управлять подпиской, откройте её страницу и нажмите «Открыть в Telegram» — или пришлите сюда ссылку на подписку.",
				Rows: [][]Action{
					{{Label: "🎁 Попробовать бесплатно", Do: "trial"}},
					{{Label: "🎁 Бесплатный тариф", Do: "free"}},
					{{Label: "🛒 Купить подписку", Do: "buy"}},
					{{Label: "💬 Поддержка", Do: "support"}},
				},
			},
		},
	}
}

func (m *Menu) Normalize() {
	if m.Screens == nil {
		m.Screens = []Screen{}
	}
	m.Main = strings.TrimSpace(m.Main)
	m.Expired = strings.TrimSpace(m.Expired)
	m.Welcome = strings.TrimSpace(m.Welcome)
	for i := range m.Screens {
		s := &m.Screens[i]
		s.ID = strings.TrimSpace(s.ID)
		s.Name = strings.TrimSpace(s.Name)
		s.Text = strings.TrimSpace(s.Text)
		s.TextMany = strings.TrimSpace(s.TextMany)
		s.Media = s.Media.normalized()
		s.MediaMany = s.MediaMany.normalized()
		s.Rows = normRows(s.Rows)
	}
}

func normRows(rows [][]Action) [][]Action {
	out := [][]Action{}
	for _, r := range rows {
		var row []Action
		for _, a := range r {
			a.Label = strings.TrimSpace(a.Label)
			a.LabelMany = strings.TrimSpace(a.LabelMany)
			a.Do = strings.TrimSpace(a.Do)
			a.To = strings.TrimSpace(a.To)
			a.URL = strings.TrimSpace(a.URL)
			a.Icon = strings.TrimSpace(a.Icon)
			a.Style = strings.TrimSpace(a.Style)
			a.Status = strings.TrimSpace(a.Status)
			a.Subs = strings.TrimSpace(a.Subs)
			if a.Label == "" && a.Do == "" {
				continue
			}
			if a.Do != "screen" {
				a.To = ""
			}
			if a.Do != "url" {
				a.URL = ""
			}
			if len(a.Tariffs) > 0 {
				var clean []string
				for _, t := range a.Tariffs {
					if t = strings.TrimSpace(t); t != "" && !slices.Contains(clean, t) {
						clean = append(clean, t)
					}
				}
				a.Tariffs = clean
			}
			row = append(row, a)
		}
		if len(row) > 0 {
			out = append(out, row)
		}
	}
	return out
}

func (m *Menu) Valid() error {
	if len(m.Screens) > MaxScreens {
		return &FieldError{"screens", fmt.Sprintf("разделов не больше %d", MaxScreens)}
	}
	ids := map[string]bool{}
	for i, s := range m.Screens {
		f := fmt.Sprintf("screens.%d", i)
		switch {
		case !screenID.MatchString(s.ID):
			return &FieldError{f + ".id", "ID раздела должен состоять из 1–12 строчных латинских букв и цифр"}
		case ids[s.ID]:
			return &FieldError{f + ".id", "два раздела с одинаковым ID: " + s.ID}
		case utf8.RuneCountInString(s.Name) > maxName:
			return &FieldError{f + ".name", fmt.Sprintf("название раздела — до %d символов", maxName)}
		case utf8.RuneCountInString(s.Text) > MaxText:
			return &FieldError{f + ".text", fmt.Sprintf("текст раздела «%s» — до %d символов", cmpOr(s.Name, s.ID), MaxText)}
		case utf8.RuneCountInString(s.TextMany) > MaxText:
			return &FieldError{f + ".text_many", fmt.Sprintf("текст раздела «%s» (2+ подписок) — до %d символов", cmpOr(s.Name, s.ID), MaxText)}
		}
		if err := s.Media.valid(f, s.Text); err != nil {
			return err
		}
		if err := s.MediaMany.valid(f+".media_many", cmpOr(s.TextMany, s.Text)); err != nil {
			return err
		}
		ids[s.ID] = true
	}
	for i, s := range m.Screens {
		if err := validRows(fmt.Sprintf("screens.%d.rows", i), s.Rows, ids, "раздел «"+cmpOr(s.Name, s.ID)+"»"); err != nil {
			return err
		}
	}
	switch {
	case m.Expired != "" && !ids[m.Expired]:
		return &FieldError{"expired", "выберите существующий раздел для истёкшей подписки"}
	case m.Main != "" && !ids[m.Main]:
		return &FieldError{"main", "главное меню указывает на несуществующий раздел"}
	case m.Welcome != "" && !ids[m.Welcome]:
		return &FieldError{"welcome", "первый экран указывает на несуществующий раздел"}
	case m.On && m.Main == "":
		return &FieldError{"main", "выберите раздел главного меню или выключите конструктор"}
	}
	return nil
}

func validRows(field string, rows [][]Action, screens map[string]bool, where string) error {
	if len(rows) > MaxRows {
		return &FieldError{field, fmt.Sprintf("%s: рядов кнопок не больше %d", where, MaxRows)}
	}
	for i, r := range rows {
		if len(r) > MaxRowWidth {
			return &FieldError{fmt.Sprintf("%s.%d", field, i), fmt.Sprintf("%s: в ряду не больше %d кнопок", where, MaxRowWidth)}
		}
		for j, a := range r {
			if err := a.valid(fmt.Sprintf("%s.%d.%d", field, i, j), screens, where); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a Action) valid(f string, screens map[string]bool, where string) error {
	switch {
	case a.Label == "" || utf8.RuneCountInString(a.Label) > MaxLabel:
		return &FieldError{f + ".label", fmt.Sprintf("%s: надпись кнопки — от 1 до %d символов", where, MaxLabel)}
	case utf8.RuneCountInString(a.LabelMany) > MaxLabel:
		return &FieldError{f + ".label_many", fmt.Sprintf("%s: надпись кнопки (2+ подписок) — до %d символов", where, MaxLabel)}
	case !Does(a.Do):
		return &FieldError{f + ".do", fmt.Sprintf("%s: неизвестное действие кнопки «%s»", where, a.Label)}
	case a.Do == "screen" && a.To == "":
		return &FieldError{f + ".to", fmt.Sprintf("%s: у кнопки «%s» не выбран раздел", where, a.Label)}
	case a.Do == "screen" && screens != nil && !screens[a.To]:
		return &FieldError{f + ".to", fmt.Sprintf("%s: кнопка «%s» ведёт на несуществующий раздел", where, a.Label)}
	case !slices.Contains([]string{"", "none", "active", "expired", "disabled"}, a.Status) || !slices.Contains([]string{"", "one", "many"}, a.Subs) || len(a.Tariffs) > 20:
		return &FieldError{f, "проверьте условия показа кнопки"}
	case a.Do == "url" && !ValidActionURL(a.URL):
		return &FieldError{f + ".url", fmt.Sprintf("%s: у кнопки «%s» ссылка должна начинаться с https:// или tg://", where, a.Label)}
	case a.Icon != "" && !emojiID.MatchString(a.Icon):
		return &FieldError{f + ".icon", fmt.Sprintf("%s: иконка кнопки «%s» — ID из 5–25 цифр", where, a.Label)}
	case !slices.Contains(Styles, a.Style):
		return &FieldError{f + ".style", fmt.Sprintf("%s: недопустимый цвет кнопки «%s»", where, a.Label)}
	}
	return nil
}

func (m *Menu) Screen(id string) (Screen, bool) {
	for _, s := range m.Screens {
		if s.ID == id {
			return s, true
		}
	}
	return Screen{}, false
}

func (m *Menu) Active() bool { return m != nil && m.On && m.Main != "" }

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func ValidActionURL(pattern string) bool {
	return ActionURL(pattern, "https://sub.example/token", 1) != ""
}

// ActionURL preserves a standalone subscription URL and escapes nested links safely.
func ActionURL(pattern, link string, chat int64) string {
	if strings.Contains(pattern, "{link}") && (link == "" || !tgate.SafeURL(link)) {
		return ""
	}
	if pattern == "{link}" {
		return link
	}
	base, tail, found := strings.Cut(pattern, "://")
	if !found {
		return ""
	}
	end := strings.IndexAny(tail, "/?#")
	if end < 0 {
		end = len(tail)
	}
	if strings.ContainsAny(base+tail[:end], "{}") {
		return ""
	}
	beforeFragment, fragment, hasFragment := strings.Cut(pattern, "#")
	path, query, hasQuery := strings.Cut(beforeFragment, "?")
	out := strings.ReplaceAll(path, "{link}", url.PathEscape(link))
	if hasQuery {
		out += "?" + strings.ReplaceAll(query, "{link}", url.QueryEscape(link))
	}
	if hasFragment {
		out += "#" + strings.ReplaceAll(fragment, "{link}", url.QueryEscape(link))
	}
	out = strings.ReplaceAll(out, "{tg_id}", strconv.FormatInt(chat, 10))
	if strings.ContainsAny(out, "{}\r\n\t ") || !tgate.SafeURL(out) {
		return ""
	}
	return out
}
