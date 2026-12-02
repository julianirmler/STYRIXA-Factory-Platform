package design

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Schlüssel in core_settings.
const (
	keyTokens   = "design.tokens"   // geprüfter JSON-Wert (Tokens)
	keyTemplate = "design.template" // schlicht | breit
	keyLogo     = "design.logo"     // JSON {key, width, height}
	keyLegal    = "design.legal"    // JSON [{title, url}]
)

const (
	maxFontBytes = 1 << 20   // WOFF2 je Datei
	maxLogoBytes = 512 << 10 // PNG
	maxLogoSide  = 2048
	maxFonts     = 20
	maxLegal     = 10
)

var (
	keyEnc   = base32.StdEncoding.WithPadding(base32.NoPadding)
	fontRE   = regexp.MustCompile(`^([a-z2-7]{26})\.woff2$`)
	logoRE   = regexp.MustCompile(`^([a-z2-7]{26})\.png$`)
	keyRE    = regexp.MustCompile(`^[a-z2-7]{26}$`)
	familyRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 -]{0,39}$`)
	weightRE = regexp.MustCompile(`^[1-9]00( [1-9]00)?$`)
)

// newKey: 128 Bit Zufall → 26 Zeichen [a-z2-7] (wie Medien).
func newKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return strings.ToLower(keyEnc.EncodeToString(b))
}

type store struct {
	db  *sql.DB
	dir string // <data>/design
	now func() time.Time
}

func (s *store) fontDir() string { return filepath.Join(s.dir, "fonts") }
func (s *store) logoDir() string { return filepath.Join(s.dir, "logo") }

// font ist eine hochgeladene Schriftdatei.
type font struct {
	ID     int64
	Key    string
	Family string
	Weight string // „400“ oder Bereich „100 900“
	Style  string // normal | italic
	Bytes  int64
}

func (f font) URL() string { return "/design/fonts/" + f.Key + ".woff2" }

func (s *store) fonts(ctx context.Context) ([]font, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, key, family, weight, style, bytes FROM design_fonts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []font
	for rows.Next() {
		var f font
		if err := rows.Scan(&f.ID, &f.Key, &f.Family, &f.Weight, &f.Style, &f.Bytes); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// families: Namen aller hochgeladenen Schriften, ohne Doppelte, in Reihenfolge.
func families(fs []font) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range fs {
		if !seen[f.Family] {
			seen[f.Family] = true
			out = append(out, f.Family)
		}
	}
	return out
}

// checkFontMeta prüft Familie, Gewicht und Stil aus dem Formular.
func checkFontMeta(family, weight, style string) (string, string, string, error) {
	family = strings.Join(strings.Fields(family), " ")
	if !familyRE.MatchString(family) {
		return "", "", "", inputError("Name der Schrift: 1 bis 40 Zeichen, nur Buchstaben (ohne Umlaute), Ziffern, Leerzeichen und Bindestrich.")
	}
	for _, s := range systemFonts {
		if strings.EqualFold(family, s.ID) {
			return "", "", "", inputError("Dieser Name ist für Systemschriften reserviert.")
		}
	}
	weight = strings.TrimSpace(weight)
	if weight == "" {
		weight = "400"
	}
	if !weightRE.MatchString(weight) {
		return "", "", "", inputError("Stärke: eine Zahl von 100 bis 900 (z. B. 400) oder ein Bereich wie „100 900“ für variable Schriften.")
	}
	if a, b, ok := strings.Cut(weight, " "); ok && a >= b {
		return "", "", "", inputError("Stärke: Der Bereich muss aufsteigen, z. B. „100 900“.")
	}
	if style == "" {
		style = "normal"
	}
	if style != "normal" && style != "italic" {
		return "", "", "", inputError("Stil: normal oder kursiv.")
	}
	return family, weight, style, nil
}

// isWOFF2 prüft die Magic Bytes „wOF2“ und die Mindestlänge des Kopfs (48 Byte).
func isWOFF2(b []byte) bool {
	return len(b) >= 48 && bytes.HasPrefix(b, []byte("wOF2"))
}

func (s *store) addFont(ctx context.Context, family, weight, style string, data []byte, userID int64) (font, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM design_fonts`).Scan(&n); err != nil {
		return font{}, err
	}
	if n >= maxFonts {
		return font{}, inputError(fmt.Sprintf("Höchstens %d Schriftdateien – bitte zuerst eine nicht benötigte löschen.", maxFonts))
	}
	f := font{Key: newKey(), Family: family, Weight: weight, Style: style, Bytes: int64(len(data))}
	p := filepath.Join(s.fontDir(), f.Key+".woff2")
	if err := writeAtomic(p, data); err != nil {
		return font{}, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO design_fonts (key, family, weight, style, bytes, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		f.Key, f.Family, f.Weight, f.Style, f.Bytes, sql.NullInt64{Int64: userID, Valid: userID != 0}, s.now().UTC().Format(time.RFC3339))
	if err != nil {
		os.Remove(p)
		return font{}, err
	}
	f.ID, _ = res.LastInsertId()
	return f, nil
}

var errNotFound = inputError("Die Schrift gibt es nicht (mehr).")

// deleteFont entfernt Zeile und Datei. inUse: Namen, die die Tokens verwenden.
func (s *store) deleteFont(ctx context.Context, id int64, inUse map[string]bool) error {
	var f font
	err := s.db.QueryRowContext(ctx, `SELECT key, family FROM design_fonts WHERE id = ?`, id).Scan(&f.Key, &f.Family)
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if inUse[f.Family] {
		var others int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM design_fonts WHERE family = ? AND id <> ?`, f.Family, id).Scan(&others); err != nil {
			return err
		}
		if others == 0 {
			return inputError(fmt.Sprintf("„%s“ ist als Schrift ausgewählt. Bitte zuerst unter „Farben und Schriften“ eine andere wählen.", f.Family))
		}
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM design_fonts WHERE id = ?`, id); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(s.fontDir(), f.Key+".woff2")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *store) fontExists(ctx context.Context, key string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM design_fonts WHERE key = ?`, key).Scan(&n)
	return n > 0, err
}

// logo ist das hochgeladene Logo (Setting keyLogo).
type logo struct {
	Key    string `json:"key"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func (l logo) URL() string {
	if !keyRE.MatchString(l.Key) {
		return ""
	}
	return "/design/logo/" + l.Key + ".png"
}

func parseLogo(raw string) logo {
	var l logo
	if raw == "" || json.Unmarshal([]byte(raw), &l) != nil || !keyRE.MatchString(l.Key) || l.Width <= 0 || l.Height <= 0 {
		return logo{}
	}
	return l
}

// checkPNG prüft Signatur und Kopf (IHDR) per Standardbibliothek – keine
// Bildverarbeitung (ADR-001).
func checkPNG(b []byte) (w, h int, err error) {
	if !bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
		return 0, 0, inputError("Nur PNG-Dateien sind als Logo erlaubt (für Transparenz). SVG ist aus Sicherheitsgründen ausgeschlossen.")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return 0, 0, inputError("Die PNG-Datei ist beschädigt.")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxLogoSide || cfg.Height > maxLogoSide {
		return 0, 0, inputError(fmt.Sprintf("Das Logo darf höchstens %d × %d Pixel groß sein.", maxLogoSide, maxLogoSide))
	}
	return cfg.Width, cfg.Height, nil
}

// legalLink ist ein Rechtslink (Setting keyLegal).
type legalLink struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// checkLegal liest Zeilen „Titel | Adresse“. Adresse: eigener Pfad oder https.
func checkLegal(in string) ([]legalLink, error) {
	var out []legalLink
	for i, line := range strings.Split(strings.ReplaceAll(in, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		title, addr, ok := strings.Cut(line, "|")
		title, addr = strings.Join(strings.Fields(title), " "), strings.TrimSpace(addr)
		if !ok || title == "" || addr == "" {
			return nil, inputError(fmt.Sprintf("Zeile %d: bitte „Titel | Adresse“ angeben, z. B. „Impressum | /impressum“.", i+1))
		}
		if utf8.RuneCountInString(title) > 60 {
			return nil, inputError(fmt.Sprintf("Zeile %d: Der Titel ist zu lang (höchstens 60 Zeichen).", i+1))
		}
		if !validLinkURL(addr) {
			return nil, inputError(fmt.Sprintf("Zeile %d: Adresse muss ein eigener Pfad (/impressum) oder eine https-Adresse sein.", i+1))
		}
		out = append(out, legalLink{title, addr})
	}
	if len(out) > maxLegal {
		return nil, inputError(fmt.Sprintf("Höchstens %d Rechtslinks.", maxLegal))
	}
	return out, nil
}

func validLinkURL(s string) bool {
	if len(s) > 300 || strings.ContainsAny(s, " \t\\\"'<>`") {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	if strings.HasPrefix(s, "/") {
		return !strings.HasPrefix(s, "//")
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

func parseLegal(raw string) []legalLink {
	var ls []legalLink
	if raw == "" || json.Unmarshal([]byte(raw), &ls) != nil {
		return nil
	}
	out := ls[:0]
	for _, l := range ls { // erneut prüfen: nichts Ungeprüftes in die Seite
		if l.Title != "" && validLinkURL(l.URL) {
			out = append(out, l)
		}
	}
	return out
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".upload-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp.Name(), 0o600)
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		os.Remove(tmp.Name())
	}
	return werr
}

func itoa(n int) string { return strconv.Itoa(n) }
