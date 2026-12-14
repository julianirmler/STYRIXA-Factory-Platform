package shop

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Downloads per signiertem Link (Session 5.6): /shop/download/<id>.<exp>.<sig>
// mit sig = HMAC-SHA256(id|exp) über den Schlüssel shop.download_key. GET
// zeigt nur eine Seite (Mail-Scanner verbrauchen keine Abrufe), erst POST
// zählt und liefert die Datei. Gültig 30 Tage, 10 Abrufe.

const pathDownload = "/shop/download/"

func (m *module) mountDownloads(mux *http.ServeMux) {
	mux.HandleFunc("GET /shop/download/{token}", m.downloadPage)
	mux.HandleFunc("POST /shop/download/{token}", m.downloadFile)
}

// downloadKey liefert den HMAC-Schlüssel und legt ihn beim ersten Gebrauch an.
func (m *module) downloadKey(ctx context.Context) ([]byte, error) {
	if m.d.Settings == nil {
		return nil, errors.New("shop: keine Settings")
	}
	s, err := m.d.Settings.Get(ctx, core.KeyShopDownloadKey)
	if err != nil {
		return nil, err
	}
	if k, err := hex.DecodeString(s); err == nil && len(k) == 32 {
		return k, nil
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := m.d.Settings.Set(ctx, core.KeyShopDownloadKey, hex.EncodeToString(k)); err != nil {
		return nil, err
	}
	// Zwei Anfragen gleichzeitig: Es gilt, was gespeichert ist.
	s, err = m.d.Settings.Get(ctx, core.KeyShopDownloadKey)
	if err != nil {
		return nil, err
	}
	return hex.DecodeString(s)
}

func grantSig(key []byte, id, exp int64) string {
	h := hmac.New(sha256.New, key)
	fmt.Fprintf(h, "%d|%d", id, exp)
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

func grantToken(key []byte, id, exp int64) string {
	return strconv.FormatInt(id, 10) + "." + strconv.FormatInt(exp, 10) + "." + grantSig(key, id, exp)
}

// parseGrantToken prüft Form und Signatur (nicht Ablauf/Abrufe).
func parseGrantToken(key []byte, tok string) (id, exp int64, ok bool) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return 0, 0, false
	}
	id, err1 := strconv.ParseInt(parts[0], 10, 64)
	exp, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || id <= 0 {
		return 0, 0, false
	}
	want := grantSig(key, id, exp)
	return id, exp, hmac.Equal([]byte(want), []byte(parts[2]))
}

// grantLink ist ein Download-Link für die Mail.
type grantLink struct {
	Name    string
	URL     string
	Expires time.Time
}

// grantLinks liefert die Links einer Bestellung – nur wenn sie bezahlt ist.
func (m *module) grantLinks(ctx context.Context, o orderDoc, base string) ([]grantLink, error) {
	if !o.paid() || !o.HasDigital {
		return nil, nil
	}
	rows, err := m.d.DB.QueryContext(ctx, `SELECT g.id, g.expires_at, d.name FROM shop_download_grants g
		JOIN shop_downloads d ON d.id = g.download_id WHERE g.order_id = ? ORDER BY g.order_item_id, d.name`, o.ID)
	if err != nil {
		return nil, err
	}
	type row struct {
		id, exp int64
		name    string
	}
	var rs []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.exp, &r.name); err != nil {
			rows.Close()
			return nil, err
		}
		rs = append(rs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(rs) == 0 {
		return nil, err
	}
	key, err := m.downloadKey(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]grantLink, len(rs))
	for i, r := range rs {
		out[i] = grantLink{Name: r.name, URL: base + pathDownload + grantToken(key, r.id, r.exp), Expires: time.Unix(r.exp, 0).UTC()}
	}
	return out, nil
}

// grantInfo ist eine Freigabe mit Datei und Bestellstatus.
type grantInfo struct {
	ID, Exp, Uses, Max int64
	Name, FileKey      string
	Size               int64
	OrderOK            bool
}

var (
	errGrantInvalid = errors.New("ungültig")
	errGrantExpired = errors.New("abgelaufen")
	errGrantUsed    = errors.New("aufgebraucht")
)

// Kundenmeldungen (neutral, keine Auskunft über Bestellungen).
var grantMessages = map[error]string{
	errGrantInvalid: "Dieser Download-Link ist ungültig. Bitte den Link aus der E-Mail vollständig verwenden.",
	errGrantExpired: "Dieser Download-Link ist abgelaufen. Bitte wenden Sie sich an uns – wir senden Ihnen gern einen neuen.",
	errGrantUsed:    "Die erlaubte Anzahl an Downloads ist erreicht. Bitte wenden Sie sich an uns – wir senden Ihnen gern einen neuen Link.",
}

func (m *module) lookupGrant(ctx context.Context, tok string, now time.Time) (grantInfo, error) {
	var g grantInfo
	if m.d.DB == nil {
		return g, errGrantInvalid
	}
	if strings.Count(tok, ".") != 2 || m.d.Settings == nil {
		return g, errGrantInvalid
	}
	key, err := m.downloadKey(ctx)
	if err != nil {
		return g, err
	}
	id, exp, ok := parseGrantToken(key, tok)
	if !ok {
		return g, errGrantInvalid
	}
	var status, pay string
	err = m.d.DB.QueryRowContext(ctx, `SELECT g.id, g.expires_at, g.uses, g.max_uses, d.name, d.file_key, d.size_bytes, o.status, o.payment_status
		FROM shop_download_grants g JOIN shop_downloads d ON d.id = g.download_id JOIN shop_orders o ON o.id = g.order_id
		WHERE g.id = ?`, id).Scan(&g.ID, &g.Exp, &g.Uses, &g.Max, &g.Name, &g.FileKey, &g.Size, &status, &pay)
	if errors.Is(err, sql.ErrNoRows) {
		return g, errGrantInvalid
	}
	if err != nil {
		return g, err
	}
	g.OrderOK = pay == PayPaid && status != "cancelled" && status != "refunded"
	switch {
	case g.Exp != exp || !g.OrderOK: // erneuert (alter Link) bzw. storniert/erstattet
		return g, errGrantInvalid
	case now.Unix() >= g.Exp:
		return g, errGrantExpired
	case g.Uses >= g.Max:
		return g, errGrantUsed
	}
	return g, nil
}

const downloadPageHTML = `<div class="stx-shop stx-download">
{{if .Msg}}<p role="alert">{{.Msg}}</p>{{else}}
<p>Datei: <strong>{{.Name}}</strong> ({{.Size}})</p>
<p>Noch {{.Left}} von {{.Max}} Downloads möglich, gültig bis {{.Until}}.</p>
<form method="post" action="{{.Action}}">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<button type="submit" class="stx-button">Datei herunterladen</button>
</form>{{end}}
</div>`

var downloadTmpl = sync.OnceValue(func() *template.Template {
	return template.Must(template.New("download").Parse(downloadPageHTML))
})

func (m *module) renderDownload(w http.ResponseWriter, r *http.Request, status int, g grantInfo, msg string) {
	var b strings.Builder
	data := map[string]any{"Msg": msg, "Name": g.Name, "Size": humanSize(g.Size), "Left": g.Max - g.Uses, "Max": g.Max,
		"Until": time.Unix(g.Exp, 0).UTC().Format("02.01.2006"), "Action": r.URL.Path, "CSRF": core.PublicCSRF(w, r)}
	if err := downloadTmpl().Execute(&b, data); err != nil {
		m.fail(w, r, err)
		return
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if m.d.Site == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(b.String()))
		return
	}
	m.d.Site.Page(w, r, status, core.PublicView{Title: "Download", Path: r.URL.Path, NoIndex: true, NoStore: true,
		Body: template.HTML(b.String())})
}

func grantStatus(err error) int {
	if errors.Is(err, errGrantInvalid) {
		return http.StatusNotFound
	}
	return http.StatusGone
}

func (m *module) downloadPage(w http.ResponseWriter, r *http.Request) {
	g, err := m.lookupGrant(r.Context(), r.PathValue("token"), time.Now())
	if msg, ok := grantMessages[err]; ok {
		m.renderDownload(w, r, grantStatus(err), g, msg)
		return
	}
	if err != nil {
		m.fail(w, r, err)
		return
	}
	m.renderDownload(w, r, http.StatusOK, g, "")
}

// downloadFile zählt einen Abruf atomar und liefert die Datei als Anhang.
func (m *module) downloadFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now()
	g, err := m.lookupGrant(ctx, r.PathValue("token"), now)
	if msg, ok := grantMessages[err]; ok {
		m.renderDownload(w, r, grantStatus(err), g, msg)
		return
	}
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if !core.CheckPublicCSRF(r) {
		m.renderDownload(w, r, http.StatusForbidden, g, "Sicherheitsprüfung fehlgeschlagen. Bitte die Seite neu laden und erneut versuchen.")
		return
	}
	if !validKey(g.FileKey) {
		m.fail(w, r, errors.New("shop: ungültiger Dateischlüssel"))
		return
	}
	f, err := os.Open(filepath.Join(m.downloadsDir(), g.FileKey))
	if err != nil {
		m.fail(w, r, err)
		return
	}
	defer f.Close()
	res, err := m.d.DB.ExecContext(ctx, `UPDATE shop_download_grants SET uses = uses + 1
		WHERE id = ? AND uses < max_uses AND expires_at > ?`, g.ID, now.Unix())
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		m.renderDownload(w, r, http.StatusGone, g, grantMessages[errGrantUsed])
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	cd := mime.FormatMediaType("attachment", map[string]string{"filename": g.Name})
	if cd == "" {
		cd = "attachment"
	}
	h.Set("Content-Disposition", cd)
	h.Set("Content-Length", strconv.FormatInt(g.Size, 10))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusOK)
	if _, err := f.WriteTo(w); err != nil {
		slog.Warn("shop: Download abgebrochen", "grant", g.ID)
	}
}

// humanSize: „1,5 MB“.
func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return strings.Replace(strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64), ".", ",", 1) + " MB"
	case n >= 1<<10:
		return strconv.FormatInt((n+512)>>10, 10) + " KB"
	}
	return strconv.FormatInt(n, 10) + " Byte"
}

// renewGrants setzt alle Freigaben einer bezahlten Bestellung neu (30 Tage,
// Zähler 0) – alte Links werden ungültig – und reiht die Mail ein.
func renewGrants(ctx context.Context, db *sql.DB, number string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM shop_orders WHERE number = ? AND payment_status = ? AND status NOT IN ('cancelled', 'refunded')`,
		number, PayPaid).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return errOrderState
	}
	if err != nil {
		return err
	}
	if _, err = createGrants(ctx, tx, id, now); err != nil { // neue Dateien seit der Zahlung
		return err
	}
	exp := now.Add(grantValidity).Unix()
	// Ablauf muss sich ändern, damit alte Links (andere Signatur) ungültig werden.
	res, err := tx.ExecContext(ctx, `UPDATE shop_download_grants SET uses = 0,
		expires_at = CASE WHEN expires_at = ? THEN ? + 1 ELSE ? END WHERE order_id = ?`, exp, exp, exp, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return inputError("Diese Bestellung enthält keine Download-Dateien.")
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'downloads', ?)`,
		id, "Download-Links erneuert (30 Tage, 10 Abrufe)"); err != nil {
		return err
	}
	if err = enqueueMail(ctx, tx, id, mailDownloads, now); err != nil {
		return err
	}
	return tx.Commit()
}
