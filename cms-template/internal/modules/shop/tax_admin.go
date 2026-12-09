package shop

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Shop · Steuern (Session 5.4, R-STE-1/2): OSS-Schalter mit Schwellen-Anzeige,
// Steuersätze je Land mit Gültigkeit, OSS-Export je Quartal. Nur Admins.

const pathTaxes = "/admin/shop/taxes"

func (m *module) mountTaxes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/shop/taxes", m.taxPage)
	mux.HandleFunc("POST /admin/shop/taxes/oss", m.taxSaveOSS)
	mux.HandleFunc("POST /admin/shop/taxes/rates", m.taxAddRate)
	mux.HandleFunc("POST /admin/shop/taxes/rates/delete", m.taxDeleteRate)
	mux.HandleFunc("GET /admin/shop/taxes/oss.csv", m.ossExport)
}

// ---------- Bereitschaft ----------

// taxReadiness: Sitz in der EU, keine unzulässige Kombination, und für jede
// benötigte Steuerklasse in jedem möglichen Steuerland ein heute gültiger
// Satz. Mit OSS ist jedes EU-Land möglich (Downloads gehen an Rechnungs-
// adressen in der ganzen EU, Geoblocking-VO).
func (m *module) taxReadiness(ctx context.Context) ([]core.ReadinessIssue, error) {
	rule, err := m.taxRule(ctx)
	if err != nil {
		return nil, err
	}
	switch rule.Check() {
	case ErrCountryNotEU:
		return []core.ReadinessIssue{{Text: "Shop: Sitz außerhalb der EU wird nicht unterstützt.", Link: core.PathLegal}}, nil
	case ErrSmallBusinessOSS:
		return []core.ReadinessIssue{{Text: "Shop: Kleinunternehmerregelung und OSS schließen sich aus – bitte mit der Steuerberatung klären und eines ausschalten.", Link: pathTaxes}}, nil
	}
	var out []core.ReadinessIssue
	// Liefergebiete nur innerhalb der EU (entschieden 08.12.2026).
	rows, err := m.d.DB.QueryContext(ctx, `SELECT name, countries FROM shop_shipping_methods WHERE active = 1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name, countries string
		if err := rows.Scan(&name, &countries); err != nil {
			rows.Close()
			return nil, err
		}
		var bad []string
		for _, c := range strings.Split(countries, ",") {
			if c = strings.ToUpper(strings.TrimSpace(c)); c != "" && !isEU(c) {
				bad = append(bad, c)
			}
		}
		if len(bad) > 0 {
			out = append(out, core.ReadinessIssue{Text: fmt.Sprintf("Shop: Versandart „%s“ liefert außerhalb der EU (%s) – das wird noch nicht unterstützt.",
				name, strings.Join(bad, ", ")), Link: pathShopSettings})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if rule.SmallBusiness {
		return out, nil // 0 %, keine Sätze nötig
	}
	missing, err := missingRates(ctx, m.d.DB, rule, time.Now())
	if err != nil {
		return nil, err
	}
	if len(missing) > 0 {
		shown := missing
		if len(shown) > 6 {
			shown = append(shown[:6:6], fmt.Sprintf("und %d weitere", len(missing)-6))
		}
		out = append(out, core.ReadinessIssue{Text: "Shop: Steuersatz fehlt – " + strings.Join(shown, ", ") + ".", Link: pathTaxes})
	}
	return out, nil
}

// missingRates listet „Land Klasse“ ohne gültigen Satz am Stichtag. Benötigt
// werden alle Klassen aktiver Produkte außer „zero“ – Versandkosten folgen
// den Waren (Aufteilung nach Entgelten, Entscheidung 08.12.2026).
func missingRates(ctx context.Context, db *sql.DB, rule TaxRule, at time.Time) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT tax_class FROM shop_products WHERE status = 'active'`)
	if err != nil {
		return nil, err
	}
	var classes []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			rows.Close()
			return nil, err
		}
		if c != "zero" {
			classes = append(classes, c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	countries := []string{rule.ShopCountry}
	if rule.OSS {
		countries = euCountries
	}
	var out []string
	for _, c := range countries {
		for _, cl := range classes {
			_, err := TaxRate(ctx, db, c, cl, at)
			if errors.Is(err, ErrNoTaxRate) {
				out = append(out, c+" "+classLabel(cl))
			} else if err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func classLabel(c string) string {
	for _, o := range taxClasses {
		if o.Value == c {
			return o.Label
		}
	}
	return c
}

// ---------- Schwelle und Zeiträume ----------

// periodStart liefert den Beginn (Mitternacht in Österreich, MEZ/MESZ) als
// UTC-Text im Format von datetime('now'). Quartalsanfänge 1.4., 1.7. und 1.10.
// liegen immer in der Sommerzeit (+2 h), der 1.1. in der Winterzeit (+1 h) –
// so braucht das Binary keine Zeitzonen-Datenbank.
func periodStart(year, month int) string {
	off := 2
	if month == 1 {
		off = 1
	}
	return time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC).Add(-time.Duration(off) * time.Hour).Format(historyLayout)
}

// quarterBounds: [von, bis) des Quartals q (1–4) als UTC-Text.
func quarterBounds(year, q int) (string, string) {
	from := periodStart(year, 3*q-2)
	if q == 4 {
		return from, periodStart(year+1, 1)
	}
	return from, periodStart(year, 3*q+1)
}

// crossBorderNet: Nettoumsatz eines Jahres mit Leistungsort in einem anderen
// EU-Land (Schwelle 10.000 €), abzüglich der im Jahr abgeschlossenen
// Erstattungen (5.8).
func crossBorderNet(ctx context.Context, db *sql.DB, shopCountry string, year int) (Cents, error) {
	from, to := periodStart(year, 1), periodStart(year+1, 1)
	var sales, refunds int64
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(SUM(t.gross_cents - t.tax_cents), 0)
		FROM shop_order_taxes t JOIN shop_orders o ON o.id = t.order_id
		WHERE o.paid_at >= ? AND o.paid_at < ? AND t.supply_country <> ?`, from, to, shopCountry).Scan(&sales); err != nil {
		return 0, err
	}
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(SUM(t.gross_cents - t.tax_cents), 0)
		FROM shop_refund_taxes t JOIN shop_refunds r ON r.id = t.refund_id
		WHERE r.status = 'done' AND r.done_at >= ? AND r.done_at < ? AND t.supply_country <> ?`, from, to, shopCountry).Scan(&refunds); err != nil {
		return 0, err
	}
	return Cents(sales - refunds), nil
}

// ---------- OSS-Export (R-STE-2) ----------

// ossRow ist eine Zeile der OSS-Meldung: Mitgliedstaat × Satz. Period ist nur
// bei Berichtigungen gesetzt („2026-Q2“: Zeitraum der ursprünglichen Meldung).
type ossRow struct {
	Country string
	Period  string
	RateBP  int64
	Net     Cents
	Tax     Cents
}

// ossReport: Umsätze des Quartals (abzüglich Erstattungen zu Zahlungen
// desselben Quartals) und Berichtigungen früherer Zeiträume – Erstattungen
// im Quartal zu Zahlungen aus früheren Quartalen, negativ.
type ossReport struct {
	Rows        []ossRow
	Corrections []ossRow
}

// ossRows summiert die bezahlten Bestellungen eines Quartals, die in einem
// anderen EU-Land besteuert werden, und zieht Erstattungen ab (5.8).
func ossRows(ctx context.Context, db *sql.DB, shopCountry string, year, q int) (ossReport, error) {
	from, to := quarterBounds(year, q)
	type key struct {
		country, period string
		rate            int64
	}
	cur := map[key]*ossRow{}
	corr := map[key]*ossRow{}
	add := func(m map[key]*ossRow, k key, net, tax int64) {
		r := m[k]
		if r == nil {
			r = &ossRow{Country: k.country, Period: k.period, RateBP: k.rate}
			m[k] = r
		}
		r.Net += Cents(net)
		r.Tax += Cents(tax)
	}
	rows, err := db.QueryContext(ctx, `SELECT t.tax_country, t.rate_bp, SUM(t.gross_cents - t.tax_cents), SUM(t.tax_cents)
		FROM shop_order_taxes t JOIN shop_orders o ON o.id = t.order_id
		WHERE o.paid_at >= ? AND o.paid_at < ? AND t.tax_country <> ?
		GROUP BY t.tax_country, t.rate_bp`, from, to, shopCountry)
	if err != nil {
		return ossReport{}, err
	}
	for rows.Next() {
		var k key
		var net, tax int64
		if err := rows.Scan(&k.country, &k.rate, &net, &tax); err != nil {
			rows.Close()
			return ossReport{}, err
		}
		add(cur, k, net, tax)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return ossReport{}, err
	}
	rrows, err := db.QueryContext(ctx, `SELECT t.tax_country, t.rate_bp, o.paid_at, t.gross_cents - t.tax_cents, t.tax_cents
		FROM shop_refund_taxes t JOIN shop_refunds r ON r.id = t.refund_id JOIN shop_orders o ON o.id = r.order_id
		WHERE r.status = 'done' AND r.done_at >= ? AND r.done_at < ? AND t.tax_country <> ? AND o.paid_at IS NOT NULL`, from, to, shopCountry)
	if err != nil {
		return ossReport{}, err
	}
	for rrows.Next() {
		var k key
		var paid string
		var net, tax int64
		if err := rrows.Scan(&k.country, &k.rate, &paid, &net, &tax); err != nil {
			rrows.Close()
			return ossReport{}, err
		}
		if paid >= from {
			add(cur, k, -net, -tax)
			continue
		}
		if t, err := time.ParseInLocation(historyLayout, paid, time.UTC); err == nil {
			l, _ := viennaTime(t) // Quartale nach österreichischer Zeit wie quarterBounds
			k.period = fmt.Sprintf("%d-Q%d", l.Year(), (int(l.Month())+2)/3)
		}
		add(corr, k, -net, -tax)
	}
	rrows.Close()
	if err := rrows.Err(); err != nil {
		return ossReport{}, err
	}
	sorted := func(m map[key]*ossRow) []ossRow {
		var out []ossRow
		for _, r := range m {
			if r.Net != 0 || r.Tax != 0 {
				out = append(out, *r)
			}
		}
		sort.Slice(out, func(i, j int) bool {
			a, b := out[i], out[j]
			if a.Country != b.Country {
				return a.Country < b.Country
			}
			if a.Period != b.Period {
				return a.Period < b.Period
			}
			return a.RateBP > b.RateBP
		})
		return out
	}
	return ossReport{Rows: sorted(cur), Corrections: sorted(corr)}, nil
}

// vatCode: Länderkennzeichen der MwSt-Systeme – Griechenland ist dort „EL“.
func vatCode(iso string) string {
	if iso == "GR" {
		return "EL"
	}
	return iso
}

// csvDecimal formatiert Cent bzw. Basispunkte als Dezimalzahl mit Komma (de-AT),
// ohne Tausenderpunkt und Währung: 123456 → „1234,56“, -500 → „-5,00“.
func csvDecimal(n int64) string {
	if n < 0 {
		return "-" + Cents(-n).Input()
	}
	return Cents(n).Input()
}

// ossCSV erzeugt die Datei (Semikolon wegen Dezimalkomma, CRLF für Tabellen-
// programme). Inhalt: nur Ländercodes, Zeiträume und Zahlen – keine
// Formel-Injektion möglich. Berichtigungen früherer Zeiträume folgen in einem
// eigenen Abschnitt.
func ossCSV(rep ossReport) string {
	var b strings.Builder
	b.WriteString("Mitgliedstaat;Steuersatz;Netto;USt\r\n")
	for _, r := range rep.Rows {
		fmt.Fprintf(&b, "%s;%s;%s;%s\r\n", vatCode(r.Country), csvDecimal(r.RateBP), csvDecimal(int64(r.Net)), csvDecimal(int64(r.Tax)))
	}
	if len(rep.Corrections) > 0 {
		b.WriteString("\r\nBerichtigungen früherer Zeiträume\r\n")
		b.WriteString("Mitgliedstaat;Zeitraum;Steuersatz;Netto;USt\r\n")
		for _, r := range rep.Corrections {
			fmt.Fprintf(&b, "%s;%s;%s;%s;%s\r\n", vatCode(r.Country), r.Period, csvDecimal(r.RateBP), csvDecimal(int64(r.Net)), csvDecimal(int64(r.Tax)))
		}
	}
	return b.String()
}

func (m *module) ossExport(w http.ResponseWriter, r *http.Request) {
	if m.d.DB == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	year, err1 := strconv.Atoi(r.URL.Query().Get("jahr"))
	q, err2 := strconv.Atoi(r.URL.Query().Get("quartal"))
	if err1 != nil || err2 != nil || year < 2021 || year > 9998 || q < 1 || q > 4 {
		http.Error(w, "Bitte Jahr und Quartal wählen.", http.StatusBadRequest)
		return
	}
	rule, err := m.taxRule(r.Context())
	var rows ossReport
	if err == nil {
		rows, err = ossRows(r.Context(), m.d.DB, rule.ShopCountry, year, q)
	}
	if err != nil {
		slog.Error("shop: OSS-Export", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="oss-%d-Q%d.csv"`, year, q))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(ossCSV(rows)))
}

// ---------- Admin-Seite ----------

type rateCell struct {
	Rate string // „20“, „5,5“; "" = kein Satz
}

type rateMatrixRow struct {
	Country, Name string
	Cells         []rateCell
}

type rateHistRow struct {
	Class, ClassLabel, Rate, From, To string
	Current, Future                   bool
}

type taxView struct {
	Disclaimer    string
	Ready         *readyState
	Error         string
	Saved         string
	Rule          TaxRule
	ShopName      string
	Year          int
	PrevYear      int
	CurNet        Cents
	PrevNet       Cents
	Threshold     Cents
	OverThreshold bool
	Classes       []option
	Matrix        []rateMatrixRow
	Country       string
	CountryName   string
	Countries     []core.Country
	History       []rateHistRow
	NewRate       struct{ Class, Rate, From string }
	Years         []int
	Quarters      []int
	Quarter       int
}

// matrixClasses: Spalten der Übersicht (ohne „zero“ – überall 0 %).
func matrixClasses() []option {
	var out []option
	for _, o := range taxClasses {
		if o.Value != "zero" {
			out = append(out, o)
		}
	}
	return out
}

// rateText: Basispunkte als Prozent ohne unnötige Nullen („20“, „5,5“, „4,9“).
func rateText(bp int64) string {
	s := strconv.FormatInt(bp/100, 10)
	if f := bp % 100; f != 0 {
		fs := fmt.Sprintf("%02d", f)
		s += "," + strings.TrimRight(fs, "0")
	}
	return s
}

func (m *module) taxPage(w http.ResponseWriter, r *http.Request) {
	m.renderTaxes(w, r, http.StatusOK, taxView{Country: r.URL.Query().Get("land"), Saved: r.URL.Query().Get("gespeichert")})
}

func (m *module) renderTaxes(w http.ResponseWriter, r *http.Request, status int, v taxView) {
	if m.d.DB == nil || m.d.Admin == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()
	fail := func(err error) {
		slog.Error("shop: Steuern", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	}
	rule, err := m.taxRule(ctx)
	if err != nil {
		fail(err)
		return
	}
	now := time.Now()
	v.Disclaimer, v.Ready, v.Rule, v.Classes = core.LegalDisclaimer, m.readyState(ctx), rule, matrixClasses()
	v.ShopName = core.CountryName(rule.ShopCountry)
	v.Year, v.PrevYear, v.Threshold = now.Year(), now.Year()-1, OSSThreshold
	v.Years, v.Quarters = []int{v.Year, v.PrevYear}, []int{1, 2, 3, 4}
	v.Quarter = (int(now.Month())-1)/3 + 1
	if v.CurNet, err = crossBorderNet(ctx, m.d.DB, rule.ShopCountry, v.Year); err != nil {
		fail(err)
		return
	}
	if v.PrevNet, err = crossBorderNet(ctx, m.d.DB, rule.ShopCountry, v.PrevYear); err != nil {
		fail(err)
		return
	}
	v.OverThreshold = v.CurNet > OSSThreshold || v.PrevNet > OSSThreshold

	// Übersicht: heute gültige Sätze aller EU-Länder.
	for _, c := range euCountries {
		row := rateMatrixRow{Country: c, Name: core.CountryName(c)}
		for _, cl := range v.Classes {
			bp, err := TaxRate(ctx, m.d.DB, c, cl.Value, now)
			switch {
			case errors.Is(err, ErrNoTaxRate):
				row.Cells = append(row.Cells, rateCell{})
			case err != nil:
				fail(err)
				return
			default:
				row.Cells = append(row.Cells, rateCell{Rate: rateText(bp)})
			}
		}
		v.Matrix = append(v.Matrix, row)
	}

	// Verlauf des gewählten Landes.
	if !isEU(v.Country) {
		v.Country = rule.ShopCountry
		if !isEU(v.Country) {
			v.Country = "AT"
		}
	}
	v.CountryName = core.CountryName(v.Country)
	for _, c := range core.Countries {
		if isEU(c.Code) {
			v.Countries = append(v.Countries, c)
		}
	}
	today := now.Format("2006-01-02")
	rows, err := m.d.DB.QueryContext(ctx, `SELECT tax_class, rate_bp, valid_from, COALESCE(valid_to, '') FROM shop_tax_rates
		WHERE country = ? ORDER BY tax_class, valid_from DESC`, v.Country)
	if err != nil {
		fail(err)
		return
	}
	seenCurrent := map[string]bool{}
	for rows.Next() {
		var h rateHistRow
		var bp int64
		if err := rows.Scan(&h.Class, &bp, &h.From, &h.To); err != nil {
			rows.Close()
			fail(err)
			return
		}
		h.ClassLabel, h.Rate = classLabel(h.Class), rateText(bp)
		h.Future = h.From > today
		if !h.Future && !seenCurrent[h.Class] && (h.To == "" || h.To >= today) {
			h.Current, seenCurrent[h.Class] = true, true
		}
		v.History = append(v.History, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		fail(err)
		return
	}
	if v.NewRate.Class == "" {
		v.NewRate.Class = "standard"
	}
	m.d.Admin.Render(w, r, status, core.AdminPage{Title: "Shop · Steuern", Template: "shop/taxes.html", Data: v})
}

func (m *module) taxSaveOSS(w http.ResponseWriter, r *http.Request) {
	if m.d.Settings == nil || m.d.DB == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	on := r.PostFormValue("oss") == "1"
	rule, err := m.taxRule(r.Context())
	if err != nil {
		slog.Error("shop: OSS", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	if on && rule.SmallBusiness {
		m.renderTaxes(w, r, http.StatusBadRequest, taxView{Error: "OSS lässt sich nicht einschalten, solange unter „Rechtliches“ die Kleinunternehmerregelung gewählt ist. Bitte mit der Steuerberatung klären."})
		return
	}
	val := ""
	if on {
		val = "1"
	}
	if err := m.d.Settings.Set(r.Context(), core.KeyShopOSS, val); err != nil {
		slog.Error("shop: OSS", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, pathTaxes+"?gespeichert=oss#oss", http.StatusSeeOther)
}

// parseRate liest einen Prozentsatz („20“, „5,5“, „8.1“) in Basispunkten, 0–100 %.
func parseRate(s string) (int64, bool) {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%"))
	if s == "" || strings.ContainsAny(s, "-+ ") {
		return 0, false
	}
	c, ok := ParseCents(s)
	if !ok || c > 10000 {
		return 0, false
	}
	return int64(c), true
}

// addRate legt einen neuen Satz an. Bestehende Sätze werden nie überschrieben:
// Der neue muss nach dem jüngsten Gültigkeitsbeginn liegen; der bisherige
// endet am Vortag.
func addRate(ctx context.Context, db *sql.DB, country, class string, bp int64, from string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var last sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT MAX(valid_from) FROM shop_tax_rates WHERE country = ? AND tax_class = ?`,
		country, class).Scan(&last); err != nil {
		return err
	}
	if last.Valid && from <= last.String {
		return badf("Für %s / %s gilt schon ein Satz ab %s. Ein neuer Satz muss später beginnen – bestehende Sätze werden nicht überschrieben.",
			core.CountryName(country), classLabel(class), last.String)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE shop_tax_rates SET valid_to = date(?, '-1 day')
		WHERE country = ? AND tax_class = ? AND (valid_to IS NULL OR valid_to >= ?)`, from, country, class, from); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO shop_tax_rates (country, tax_class, rate_bp, valid_from) VALUES (?, ?, ?, ?)`,
		country, class, bp, from); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteRate entfernt einen noch nicht begonnenen Satz (Tippfehler) und
// öffnet den vorherigen wieder. Begonnene Sätze bleiben (Nachvollziehbarkeit).
func deleteRate(ctx context.Context, db *sql.DB, country, class, from, today string) error {
	if from <= today {
		return badf("Nur Sätze, die noch nicht gelten, lassen sich löschen.")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM shop_tax_rates WHERE country = ? AND tax_class = ? AND valid_from = ?`, country, class, from)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	var later int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_tax_rates WHERE country = ? AND tax_class = ? AND valid_from > ?`,
		country, class, from).Scan(&later); err != nil {
		return err
	}
	if later == 0 { // gelöscht war der jüngste: Vorgänger wieder offen
		if _, err := tx.ExecContext(ctx, `UPDATE shop_tax_rates SET valid_to = NULL WHERE country = ? AND tax_class = ?
			AND valid_from = (SELECT MAX(valid_from) FROM shop_tax_rates WHERE country = ? AND tax_class = ?)`,
			country, class, country, class); err != nil {
			return err
		}
	} else { // mittlerer gelöscht: Vorgänger endet vor dem Nachfolger
		if _, err := tx.ExecContext(ctx, `UPDATE shop_tax_rates SET valid_to = (
				SELECT date(MIN(valid_from), '-1 day') FROM shop_tax_rates WHERE country = ? AND tax_class = ? AND valid_from > ?)
			WHERE country = ? AND tax_class = ? AND valid_from = (
				SELECT MAX(valid_from) FROM shop_tax_rates WHERE country = ? AND tax_class = ? AND valid_from < ?)`,
			country, class, from, country, class, country, class, from); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func validRateClass(c string) bool { return c != "zero" && validOption(taxClasses, c) }

func (m *module) taxAddRate(w http.ResponseWriter, r *http.Request) {
	if m.d.DB == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	v := taxView{Country: strings.ToUpper(strings.TrimSpace(r.PostFormValue("country")))}
	v.NewRate.Class, v.NewRate.Rate, v.NewRate.From = r.PostFormValue("tax_class"), r.PostFormValue("rate"), strings.TrimSpace(r.PostFormValue("valid_from"))
	bp, okRate := parseRate(v.NewRate.Rate)
	_, errDate := time.Parse("2006-01-02", v.NewRate.From)
	var err error
	switch {
	case !isEU(v.Country):
		err = badf("Bitte ein EU-Land wählen.")
	case !validRateClass(v.NewRate.Class):
		err = badf("Bitte eine Steuerklasse wählen.")
	case !okRate:
		err = badf("Der Steuersatz ist ein Prozentwert zwischen 0 und 100 mit höchstens zwei Nachkommastellen, z. B. 20 oder 5,5.")
	case errDate != nil:
		err = badf("Bitte ein Datum für „gültig ab“ angeben.")
	default:
		err = addRate(r.Context(), m.d.DB, v.Country, v.NewRate.Class, bp, v.NewRate.From)
	}
	if msg := userMsg(err); msg != "" {
		v.Error = msg
		m.renderTaxes(w, r, http.StatusBadRequest, v)
		return
	}
	if err != nil {
		slog.Error("shop: Steuersatz anlegen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, pathTaxes+"?land="+v.Country+"&gespeichert=satz#verlauf", http.StatusSeeOther)
}

func (m *module) taxDeleteRate(w http.ResponseWriter, r *http.Request) {
	if m.d.DB == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	country := strings.ToUpper(strings.TrimSpace(r.PostFormValue("country")))
	class, from := r.PostFormValue("tax_class"), r.PostFormValue("valid_from")
	if !isEU(country) || !validRateClass(class) {
		http.NotFound(w, r)
		return
	}
	err := deleteRate(r.Context(), m.d.DB, country, class, from, time.Now().Format("2006-01-02"))
	switch msg := userMsg(err); {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case msg != "":
		m.renderTaxes(w, r, http.StatusBadRequest, taxView{Country: country, Error: msg})
	case err != nil:
		slog.Error("shop: Steuersatz löschen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	default:
		http.Redirect(w, r, pathTaxes+"?land="+country+"&gespeichert=geloescht#verlauf", http.StatusSeeOther)
	}
}
