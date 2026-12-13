package tgbot

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mikanbot/internal/billing"
	"mikanbot/internal/db"
	"mikanbot/internal/domain"
	"mikanbot/internal/plus"
	"mikanbot/internal/tgate"
)

// The bot's screens by the admin's templates: the whole text of a screen, and
// for a list one line of it. An empty template is mikan's screen as it is; the buttons stay
// mikan's either way.

// screenTpl is a template the page offers: Base is mikan's screen written as one, to start
// from.
type screenTpl struct {
	key, title, vars, hint, base string
}

const (
	tplSub         = "sub.screen"
	tplSubMany     = "sub.screen_many"
	tplSubs        = "subs.screen"
	tplSubItem     = "subs.item"
	tplShopList    = "shop.list"
	tplShopItem    = "shop.item"
	tplTariff      = "shop.tariff"
	tplDevices     = "devices.screen"
	tplDeviceItem  = "devices.item"
	tplConnect     = "connect.screen"
	tplTraffic     = "traffic.screen"
	tplTrafficItem = "traffic.item"
	tplDevice      = "device.screen"
)

// lineHint is said of every template.
const lineHint = "Пусто — как в mikan. Строка, где переменная оказалась пустой, не показывается; если строка списка в несколько строк, пункты списка разделяются пустой строкой. Разметка как в текстах панели: **жирный**, _курсив_, `код`."

var screenTemplates = []screenTpl{
	{tplSub, "«Подписка» — экран подписки", "{name} {state} {term} {until} {days} {traffic} {used} {limit} {left} {pools} {pool_name} {pool_traffic} {pool_used} {pool_limit} {pool_left} {reset} {devices} {link} {brand} {subs_count}",
		"{pools} — «Группа: 1,2 ГБ из 5 ГБ», {pool_traffic} — только трафик группы без названия («1,2 ГБ из 5 ГБ»), {pool_name} — название группы, {pool_used}/{pool_limit}/{pool_left} — части лимита. Если у тарифа нет групп с отдельным лимитом, строка скрывается.",
		"**Подписка «{name}»**\n{state}\n\n📅 {term}\n📦 {traffic}\n📦 {pools}\n🔄 Обновится: {reset}\n📱 Устройства: {devices}"},
	{tplSubMany, "«Подписка» (2+ подписок)", "{name} {state} {term} {until} {days} {traffic} {used} {limit} {left} {pools} {pool_name} {pool_traffic} {pool_used} {pool_limit} {pool_left} {reset} {devices} {link} {brand} {subs_count}",
		"Показывается, когда у пользователя 2 и более подписок (пусто — используется основной текст экрана «Подписка»). Поддерживает {pools}, {pool_traffic}, {pool_name}, {pool_used}, {pool_limit}, {pool_left}.",
		"**Мои подписки ({subs_count}) · «{name}»**\n{state}\n\n📅 {term}\n📦 {traffic}\n📦 {pools}\n🔄 Обновится: {reset}\n📱 Устройства: {devices}"},
	{tplSubs, "«Мои подписки» — переключение подписок", "{title} {count} {current} {list} {brand} {first_name}",
		"{title} — заголовок («Какую подписку показать?»), {count} — количество подписок, {current} — название текущей, {list} — список подписок по шаблону строки ниже.",
		"**{title}**\n\n{list}"},
	{tplSubItem, "«Мои подписки»: как выглядит одна подписка", "{n} {name} {state} {term} {until} {days} {traffic} {mark}",
		"{mark} — « ✓» справа у текущей активной подписки в боте (пусто у остальных).",
		"{n}. **{name}**{mark} — {state} · {term}"},
	{tplShopList, "«Продлить» и «Купить подписку» — меню покупки", "{title} {tariffs} {brand}",
		"{title} — заголовок («Выберите тариф» или «Продление подписки…», меняется в «Покупка»), {tariffs} — тарифы, каждый по шаблону строки ниже.",
		"**{title}**\n\n{tariffs}"},
	{tplShopItem, "Меню покупки: как выглядит один тариф", "{tariff} {terms} {limits} {traffic} {devices} {speed} {price} {description}",
		"{terms} — сроки («30 дн. – 365 дн.»), {limits} — «1000 ГБ · устройств: 3», {price} — самая низкая цена («от 199 ₽»), {description} — «Описание для покупателей» тарифа в панели.",
		"• **{tariff}** — {terms} · {limits}\n{description}"},
	{tplTariff, "Выбранный тариф: срок и способ оплаты", "{tariff} {about} {term} {limits} {traffic} {devices} {speed} {price} {description} {question}",
		"{about} — что mikan пишет второй строкой (срок и лимиты), {question} — «На какой срок?» или «Как оплатить?».",
		"**{tariff}**\n{about}\n{description}\n\n{question}"},
	{tplDevices, "«Устройства» — экран", "{title} {devices} {list} {note} {wait}",
		"{devices} — «2 из 3», {list} — устройства по шаблону строки ниже, {note} — подсказка про отвязку, {wait} — когда можно отвязать снова или итог нажатия.",
		"{wait}\n\n**{title}** · {devices}\n\n{list}\n\n{note}"},
	{tplDeviceItem, "«Устройства»: как выглядит одно устройство", "{n} {name} {info} {model} {os} {app} {traffic} {seen}",
		"{info} — всё, что mikan пишет после имени: модель, система, приложение, трафик, когда было в сети.",
		"{n}. {name} — {info}"},
	{tplConnect, "«Подключить устройство» — экран", "{link} {name} {brand}", "",
		"**Подключить устройство**\n\n1. Установите приложение: Happ (iPhone, Android), ClashFest (Android), Koala Clash (Windows), SlothClash (Windows, Mac, Linux) или другое со страницы подписки.\n2. Добавьте в него ссылку:\n`{link}`\n\nНа странице подписки — кнопки «Добавить» для всех приложений."},
	{tplTraffic, "«Докупить трафик» — меню пакетов", "{title} {packages} {name}",
		"{title} — «Трафик для подписки…», {packages} — пакеты по шаблону строки ниже.",
		"**{title}**\n\n{packages}"},
	{tplTrafficItem, "Меню пакетов: как выглядит один пакет", "{package} {about} {size} {pool} {price}",
		"{about} — «10 ГБ на основной трафик», {pool} — пул пакета, {price} — цена.",
		"• **{package}** — {about}"},
	{tplDevice, "«Докупить устройство» — экран", "{title} {name} {brand} {now} {limit} {next} {term} {left} {price} {question}",
		"{now} — «Сейчас устройств: 3, станет 4.», {term} — срок действия, {left} — сколько ещё можно докупить, {question} — «Как оплатить?».",
		"**{title}**\n\n{now}\n{term}\n{left}\n\n{question}"},
}

func templateBase(key string) string {
	for _, t := range screenTemplates {
		if t.key == key {
			return t.base
		}
	}
	return ""
}

// tpl is the admin's template under key, "" none.
func (b *Bot) tpl(key string) string {
	if b.x == nil {
		return ""
	}
	return b.x.set.Get().Texts[key]
}

// subsInSub reports whether subscription switcher buttons should be embedded directly inside
// the Subscription screen ("s") instead of showing a separate "My subscriptions" button.
func (b *Bot) subsInSub() bool {
	return b.x != nil && b.x.set.Get().SubsInSub
}

func (b *Bot) hideBuyDeviceSub() bool {
	return b.x != nil && b.x.set.Get().HideBuyDeviceSub
}

func (b *Bot) hideBuyDeviceDevs() bool {
	return b.x != nil && b.x.set.Get().HideBuyDeviceDevs
}

// screenMedia returns the optional media attachment configured for a system screen key.
func (b *Bot) screenMedia(key string) *plus.Media {
	if b.x == nil {
		return nil
	}
	m, ok := b.x.set.Get().ScreenMedia[key]
	if !ok || m.Kind == "" || m.Source == "" {
		return nil
	}
	cp := m
	return &cp
}

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

const telegramMaxCaptionUTF16 = 1024

// screenPage wraps a system screen with its optional media attachment, automatically falling
// back to plain text if dynamic content exceeds Telegram's 1024 UTF-16 code-unit caption limit.
func (b *Bot) screenPage(key, text string, kb *tgate.Keyboard) menuPage {
	p := textPage(text, kb)
	if m := b.screenMedia(key); m != nil {
		plain := html.UnescapeString(htmlTagRe.ReplaceAllString(text, ""))
		if utf16Len(plain) <= telegramMaxCaptionUTF16 {
			p.media = m
		}
	}
	return p
}

// templates are a screen's template and its line's, each mikan's when only the other is the
// admin's; ok is false when neither is.
func (b *Bot) templates(screen, item string) (string, string, bool) {
	s, i := b.tpl(screen), ""
	if item != "" {
		i = b.tpl(item)
	}
	if s == "" && i == "" {
		return "", "", false
	}
	return cmp.Or(s, templateBase(screen)), cmp.Or(i, templateBase(item)), true
}

var (
	varRe   = regexp.MustCompile(`\{([a-z_]+)\}`)
	blankRe = regexp.MustCompile(`\n{3,}`)
)

// fillTemplate is a template made the bot's HTML: a line with a variable that came out empty
// is left out (except inline-optional markers like {mark}), the variables are filled in as
// text, the lists (already HTML) as they are.
func fillTemplate(tpl string, vars, lists map[string]string) string {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(tpl, "\r\n", "\n"), "\n") {
		drop := false
		for _, m := range varRe.FindAllStringSubmatch(line, -1) {
			if m[1] == "mark" {
				// {mark} is an inline-optional marker (e.g. " ✓" on current sub, "" on others)
				// and must never drop non-current items from a list line.
				continue
			}
			v, isVar := vars[m[1]]
			l, isList := lists[m[1]]
			if isVar && strings.TrimSpace(v) == "" || isList && strings.TrimSpace(l) == "" {
				drop = true
				break
			}
		}
		if !drop {
			lines = append(lines, line)
		}
	}
	v := maps.Clone(vars)
	if v == nil {
		v = map[string]string{}
	}
	// Strip NUL bytes from variable values so user data can never collide with list sentinels.
	for k, val := range v {
		if strings.IndexByte(val, 0) >= 0 {
			v[k] = strings.ReplaceAll(val, "\x00", "")
		}
	}
	marks := make(map[string]string, len(lists))
	idx := 0
	for name, list := range lists {
		// A NUL-framed sentinel that Markdown, HTML escaping, and sanitized vars cannot contain.
		mark := "\x00LIST" + strconv.Itoa(idx) + "\x00"
		idx++
		v[name], marks[mark] = mark, list
	}
	src := strings.ReplaceAll(strings.Join(lines, "\n"), "\x00", "")
	out := render(src, v)
	for mark, list := range marks {
		out = strings.ReplaceAll(out, mark, list)
	}
	return strings.Trim(blankRe.ReplaceAllString(out, "\n\n"), "\n ")
}

// joinItems joins the lines of a list: a line template of several lines makes blocks, which a
// blank line keeps apart.
func joinItems(item string, items []string) string {
	if strings.Contains(strings.TrimSpace(item), "\n") {
		return strings.Join(items, "\n\n")
	}
	return strings.Join(items, "\n")
}

// withNotice puts what a press did above a screen, as mikan's screens do.
func withNoticeHTML(notice, text string) string {
	if notice == "" {
		return text
	}
	return html.EscapeString(notice) + "\n\n" + text
}

// subsScreenText renders the subscription switcher screen ("w") from subs.screen / subs.item templates.
func (b *Bot) subsScreenText(ctx context.Context, w *words, chat int64, list []db.User, cur db.User, now time.Time) (string, bool) {
	screen, item, ok := b.templates(tplSubs, tplSubItem)
	if !ok {
		return "", false
	}
	items := make([]string, 0, len(list))
	for i, s := range list {
		state := domain.State(s, 0, now)
		stateText := w.stateOff
		switch state {
		case domain.StateActive:
			stateText = w.stateActive
		case domain.StateExpiring:
			stateText = w.stateExpiring
		case domain.StateLimited:
			stateText = w.stateLimited
		case domain.StateExpired:
			stateText = w.stateExpired
		}
		until, days, term := w.forever, "—", w.forever
		if s.ExpiresAt.Valid {
			exp := time.Unix(s.ExpiresAt.Int64, 0).UTC()
			left := int((exp.Sub(now) + 24*time.Hour - time.Second) / (24 * time.Hour))
			until = w.date(exp)
			days = w.days(max(0, left))
			term = fmt.Sprintf(w.termUntil, until, days)
		}
		used := w.bytes(s.UsedUp + s.UsedDown)
		traffic := fmt.Sprintf(w.trafficNoLimit, used)
		if s.TrafficLimit.Valid {
			traffic = fmt.Sprintf(w.trafficOf, used, w.bytes(s.TrafficLimit.Int64))
		}
		mark := ""
		if s.ID == cur.ID {
			mark = " ✓"
		}
		items = append(items, fillTemplate(item, map[string]string{
			"n": strconv.Itoa(i + 1), "name": s.Name, "state": stateText,
			"term": term, "until": until, "days": days, "traffic": traffic, "mark": mark,
		}, nil))
	}
	renderedList := joinItems(item, items)
	text := fillTemplate(screen, map[string]string{
		"title":      w.switchTitle,
		"count":      strconv.Itoa(len(list)),
		"current":    cur.Name,
		"brand":      b.brand(ctx),
		"first_name": b.firstName(chat),
	}, map[string]string{"list": renderedList})
	return text, true
}

var poolVarTokens = []string{"{pools}", "{pool_name}", "{pool_traffic}", "{pool_used}", "{pool_limit}", "{pool_left}"}

func hasPoolVar(s string) bool {
	for _, tok := range poolVarTokens {
		if strings.Contains(s, tok) {
			return true
		}
	}
	return false
}

type poolFields struct {
	full, name, traffic, used, limit, left string
}

func buildPoolFields(w *words, p Pool) poolFields {
	used := w.bytes(p.Used)
	limit := w.withPackages(p.Limit, p.Extra)
	leftBytes := max(int64(0), p.Limit+p.Extra-p.Used)
	traffic := formatPoolTraffic(w, p)
	return poolFields{
		full:    p.Name + ": " + traffic,
		name:    p.Name,
		traffic: traffic,
		used:    used,
		limit:   limit,
		left:    w.bytes(leftBytes),
	}
}

// expandPoolLines drops lines containing any pool variable ({pools}, {pool_name}, {pool_traffic},
// {pool_used}, {pool_limit}, {pool_left}) when pools is empty, and repeats each pool-bearing line
// per pool using numbered variable keys so pool names stay Markdown-escaped.
func expandPoolLines(tpl string, pools []Pool, w *words, vars map[string]string) string {
	items := make([]poolFields, len(pools))
	fullLines := make([]string, len(pools))
	for i, p := range pools {
		items[i] = buildPoolFields(w, p)
		fullLines[i] = items[i].full
	}
	if !hasPoolVar(tpl) {
		vars["pools"] = strings.Join(fullLines, "\n")
		return tpl
	}
	lines := strings.Split(strings.ReplaceAll(tpl, "\r\n", "\n"), "\n")
	if len(items) == 0 {
		out := make([]string, 0, len(lines))
		for _, line := range lines {
			if hasPoolVar(line) {
				continue
			}
			out = append(out, line)
		}
		for _, k := range []string{"pools", "pool_name", "pool_traffic", "pool_used", "pool_limit", "pool_left"} {
			vars[k] = ""
		}
		return strings.Trim(blankRe.ReplaceAllString(strings.Join(out, "\n"), "\n\n"), "\n")
	}
	if len(items) == 1 {
		f := items[0]
		vars["pools"] = f.full
		vars["pool_name"] = f.name
		vars["pool_traffic"] = f.traffic
		vars["pool_used"] = f.used
		vars["pool_limit"] = f.limit
		vars["pool_left"] = f.left
		return tpl
	}
	out := make([]string, 0, len(lines)+len(items))
	for _, line := range lines {
		if !hasPoolVar(line) {
			out = append(out, line)
			continue
		}
		for i, f := range items {
			sfx := strconv.Itoa(i)
			kFull := "pool_item_" + sfx
			kName := "pool_name_" + sfx
			kTraf := "pool_traffic_" + sfx
			kUsed := "pool_used_" + sfx
			kLim := "pool_limit_" + sfx
			kLeft := "pool_left_" + sfx
			vars[kFull] = f.full
			vars[kName] = f.name
			vars[kTraf] = f.traffic
			vars[kUsed] = f.used
			vars[kLim] = f.limit
			vars[kLeft] = f.left
			rep := strings.NewReplacer(
				"{pools}", "{"+kFull+"}",
				"{pool_name}", "{"+kName+"}",
				"{pool_traffic}", "{"+kTraf+"}",
				"{pool_used}", "{"+kUsed+"}",
				"{pool_limit}", "{"+kLim+"}",
				"{pool_left}", "{"+kLeft+"}",
			)
			out = append(out, rep.Replace(line))
		}
	}
	vars["pools"] = strings.Join(fullLines, "\n")
	return strings.Join(out, "\n")
}

// subScreenText is the subscription screen by the template, with the line about a new link
// mikan's screen has; ok false without a template. When many is true and sub.screen_many is set,
// that multi-subscription template is used instead of sub.screen.
func (b *Bot) subScreenText(ctx context.Context, w *words, userID int64, vars map[string]string, linkLine string, many bool) (string, bool) {
	return b.subScreenTextWithPools(ctx, w, userID, vars, linkLine, many, nil)
}

func (b *Bot) subScreenTextWithPools(ctx context.Context, w *words, userID int64, vars map[string]string, linkLine string, many bool, precomputedPools []Pool) (string, bool) {
	tpl := ""
	if many {
		tpl = b.tpl(tplSubMany)
	}
	if tpl == "" {
		tpl = b.tpl(tplSub)
	}
	if tpl == "" {
		return "", false
	}
	v := maps.Clone(vars)
	pl := precomputedPools
	if pl == nil && hasPoolVar(tpl) {
		pl = b.poolsOf(ctx, userID)
	}
	tpl = expandPoolLines(tpl, pl, w, v)
	text := fillTemplate(tpl, v, nil)
	if linkLine != "" {
		text += "\n" + linkLine
	}
	return text, true
}

// tariffVars are a tariff's variables in the shop.
func (b *Bot) tariffVars(w *words, o billing.Offer, lang string) map[string]string {
	t := o.Tariff
	limits := billing.DescribeLimits(t, lang)
	v := map[string]string{
		"tariff": t.Name, "limits": limits, "price": w.cheapest(o), "description": t.Description,
		"terms":   strings.TrimSuffix(billing.DescribeOffer(o, lang), " · "+limits),
		"traffic": w.noLimit, "devices": "", "speed": "",
	}
	if t.TrafficLimit.Valid {
		v["traffic"] = w.bytes(t.TrafficLimit.Int64)
	}
	if t.DeviceLimit.Valid {
		v["devices"] = strconv.FormatInt(t.DeviceLimit.Int64, 10)
	}
	if t.SpeedLimit.Valid {
		unit := " Мбит/с"
		if lang == "en" {
			unit = " Mbit/s"
		}
		v["speed"] = strconv.FormatInt(t.SpeedLimit.Int64, 10) + unit
	}
	return v
}

// shopListText is the list of tariffs (buying and renewing) by the templates.
func (b *Bot) shopListText(ctx context.Context, lang string, w *words, title, notice string, offers []billing.Offer) (string, bool) {
	screen, item, ok := b.templates(tplShopList, tplShopItem)
	if !ok {
		return "", false
	}
	items := make([]string, 0, len(offers))
	for _, o := range offers {
		items = append(items, fillTemplate(item, b.tariffVars(w, o, lang), nil))
	}
	list := joinItems(item, items)
	if len(offers) == 0 {
		list = html.EscapeString(w.payUnavailable)
	}
	text := fillTemplate(screen, map[string]string{"title": title, "brand": b.brand(ctx)}, map[string]string{"tariffs": list})
	return withNoticeHTML(notice, text), true
}

// tariffText is one tariff's screen by the template: its terms to pick (term nil) or the
// ways to pay for one term.
func (b *Bot) tariffText(ctx context.Context, lang string, w *words, o billing.Offer, term *billing.OfferTerm, question string) (string, bool) {
	tpl := b.tpl(tplTariff)
	if tpl == "" {
		return "", false
	}
	v := b.tariffVars(w, o, lang)
	v["question"], v["about"], v["term"] = question, v["limits"], v["terms"]
	if term != nil {
		v["about"] = billing.Describe(o.Tariff, term.Days, lang)
		v["term"] = billing.TermLabel(o.Tariff, term.Days, lang)
		v["price"] = w.cheapest(billing.Offer{Stars: term.Stars, Rub: term.Rub})
	}
	return fillTemplate(tpl, v, nil), true
}

// connectTextWithLink is the screen to connect a device by the template.
func (b *Bot) connectTextWithLink(ctx context.Context, u db.User, link string) (string, bool) {
	tpl := b.tpl(tplConnect)
	if tpl == "" {
		return "", false
	}
	return fillTemplate(tpl, map[string]string{"link": link, "name": u.Name, "brand": b.brand(ctx)}, nil), true
}

// trafficText is the list of traffic packages by the templates.
func (b *Bot) trafficText(ctx context.Context, lang string, w *words, u db.User, offers []billing.PackageOffer, notice string) (string, bool) {
	screen, item, ok := b.templates(tplTraffic, tplTrafficItem)
	if !ok {
		return "", false
	}
	items := make([]string, 0, len(offers))
	for _, o := range offers {
		pool := o.Pool
		if pool == "" {
			if lang == "en" {
				pool = "main traffic"
			} else {
				pool = "основной трафик"
			}
		}
		items = append(items, fillTemplate(item, map[string]string{
			"package": o.Package.Name, "about": billing.DescribePackage(o.Package, o.Pool, lang), "pool": pool,
			"size": w.bytes(o.Package.Bytes), "price": w.cheapest(billing.Offer{Stars: o.Stars, Rub: o.Rub}),
		}, nil))
	}
	list := joinItems(item, items)
	if len(offers) == 0 {
		list = html.EscapeString(w.payUnavailable)
	}
	text := fillTemplate(screen, map[string]string{"title": fmt.Sprintf(w.trafficTitle, u.Name), "name": u.Name}, map[string]string{"packages": list})
	return withNoticeHTML(notice, text), true
}

// devicesTextWithCount is the list of a subscription's devices by the templates; what mikan's
// screen computed comes along (avoiding duplicate DeviceCount RPCs).
func (b *Bot) devicesTextWithCount(ctx context.Context, w *words, u db.User, devs []db.BoundDevice, offset, totalDevs int, devLabel string, used map[int64]int64,
	rules domain.UnbindState, waiting bool, notice string, now time.Time) (string, bool) {
	screen, item, ok := b.templates(tplDevices, tplDeviceItem)
	if !ok {
		return "", false
	}
	items := make([]string, 0, len(devs))
	for i, d := range devs {
		model, os := "", ""
		meta := []string{}
		if d.Name != "" && d.Model != "" {
			model = d.Model
			meta = append(meta, d.Model)
		}
		if d.Hwid != "" && d.Model != "" && d.Os != "" {
			os = strings.TrimSpace(d.Os + " " + d.OsVersion)
			meta = append(meta, os)
		}
		app, _, _ := strings.Cut(strings.TrimSpace(d.App), " ")
		app = strings.Replace(app, "/", " ", 1)
		if app != "" {
			meta = append(meta, app)
		}
		traffic := ""
		if n := used[d.ID]; n > 0 {
			traffic = w.bytes(n)
			meta = append(meta, traffic)
		}
		seen := w.ago(time.Unix(d.LastSeen, 0), now)
		meta = append(meta, seen)
		items = append(items, fillTemplate(item, map[string]string{
			"n": strconv.Itoa(offset + i + 1), "name": deviceName(w, d), "info": strings.Join(meta, " · "),
			"model": cmp.Or(model, d.Model), "os": cmp.Or(os, strings.TrimSpace(d.Os+" "+d.OsVersion)), "app": app, "traffic": traffic, "seen": seen,
		}, nil))
	}
	list := joinItems(item, items)
	if totalDevs == 0 {
		list = html.EscapeString(w.devicesNone)
	}
	note := ""
	if totalDevs > 0 {
		parts := []string{w.devicesNote}
		if !domain.BindsDevices(u.DeviceMode) {
			parts = append(parts, linkWordsFor(w).onlineNote)
		}
		switch r := rules.Rules.ReturnHours; {
		case rules.Rules.Off:
			parts = append(parts, w.unbindOff)
		case r == domain.ReturnNever:
			parts = append(parts, w.returnNever)
		case r > 0:
			parts = append(parts, fmt.Sprintf(w.returnNote, w.span(r)))
		}
		if left := rules.Left(); left >= 0 && !waiting {
			parts = append(parts[:1], append([]string{fmt.Sprintf(w.unbindLeft, left, rules.Rules.Limit, w.period(rules.Rules.Days))}, parts[1:]...)...)
		}
		note = strings.Join(parts, " ")
	}
	wait := notice
	if wait == "" && !rules.Next.IsZero() && totalDevs > 0 {
		wait = fmt.Sprintf(w.wait, b.when(w, rules.Next))
	}
	return fillTemplate(screen, map[string]string{"title": w.devicesTitle, "devices": devLabel, "note": note, "wait": wait},
		map[string]string{"list": list}), true
}
