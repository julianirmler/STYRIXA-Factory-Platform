package shop

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Private Download-Dateien (Session 5.2). Sie liegen unter
// <data>/shop-downloads/<key> mit Rechten 0600 und haben KEINE öffentliche
// Route: Ausgeliefert werden sie erst nach Zahlung über signierte, ablaufende
// Links (5.6). Im CGI-Modus liegt der Datenordner außerhalb des Document-Roots
// oder im per .htaccess gesperrten styrixa-data/ (ADR-012).

const (
	downloadDir = "shop-downloads"
	maxFileName = 200
)

// maxDownloadBytes: Entscheidung 03.12.2026, höchstens 300 MB je Datei
// (Variable nur für Tests).
var maxDownloadBytes int64 = 300 << 20

// downloadsDir liefert den Ordner der Download-Dateien.
func (m *module) downloadsDir() string { return filepath.Join(m.d.DataDir, downloadDir) }

func newFileKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand scheitert nicht (Go ≥ 1.24 bricht sonst ab)
	return hex.EncodeToString(b)
}

// validKey: nur unsere Zufallsnamen (32 Hex-Zeichen) – nie ein Pfad.
func validKey(k string) bool {
	if len(k) != 32 {
		return false
	}
	for _, c := range k {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// cleanFileName macht aus dem Namen der hochgeladenen Datei einen sicheren
// Anzeigenamen (für Content-Disposition in 5.6): ohne Pfad, Steuer- und
// Sonderzeichen, die in Headern stören.
func cleanFileName(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	name = path.Base(name)
	name = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), r == '"', r == '/', r == ';', r == '<', r == '>', r == '|', r == '*', r == '?', r == ':':
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(strings.Trim(name, "."))
	for utf8.RuneCountInString(name) > maxFileName {
		ext := path.Ext(name)
		if len(ext) > 16 {
			ext = ""
		}
		r := []rune(strings.TrimSuffix(name, ext))
		name = string(r[:maxFileName-utf8.RuneCountInString(ext)]) + ext
	}
	if name == "" || name == "." {
		name = "download"
	}
	return name
}

// storeFile schreibt src als neue Datei mit Zufallsnamen (0600, erst unter
// einem temporären Namen, dann umbenannt) und liefert Schlüssel, Größe und
// SHA-256. Mehr als maxDownloadBytes → errTooLarge, die Datei wird verworfen.
func (m *module) storeFile(src io.Reader) (key string, size int64, sum string, err error) {
	dir := m.downloadsDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, "", err
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return "", 0, "", err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Chmod(0o600); err != nil {
		return "", 0, "", err
	}
	h := sha256.New()
	size, err = io.Copy(io.MultiWriter(tmp, h), io.LimitReader(src, maxDownloadBytes+1))
	if err != nil {
		return "", 0, "", err
	}
	if size > maxDownloadBytes {
		return "", 0, "", errTooLarge
	}
	if size == 0 {
		return "", 0, "", inputError("Die Datei ist leer.")
	}
	if err = tmp.Sync(); err != nil {
		return "", 0, "", err
	}
	if err = tmp.Close(); err != nil {
		return "", 0, "", err
	}
	key = newFileKey()
	if err = os.Rename(tmp.Name(), filepath.Join(dir, key)); err != nil {
		return "", 0, "", err
	}
	return key, size, hex.EncodeToString(h.Sum(nil)), nil
}

var errTooLarge = inputError(fmt.Sprintf("Die Datei ist zu groß (höchstens %d MB).", 300))

// removeFiles löscht Download-Dateien; Fehler werden nur protokolliert (der
// DB-Eintrag ist schon weg, eine liegengebliebene Datei ist nicht abrufbar).
func (m *module) removeFiles(keys []string) {
	for _, k := range keys {
		if !validKey(k) {
			continue
		}
		if err := os.Remove(filepath.Join(m.downloadsDir(), k)); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Error("shop: Download-Datei nicht gelöscht", "key", k, "err", err)
		}
	}
}

// uploadDownload nimmt eine Datei als Multipart-Strom entgegen (Felder
// variant_id, dann file). Das CSRF-Token kommt im Header X-CSRF-Token, damit
// der Kern den Body nicht vorab einliest (300 MB nicht in den Speicher und
// nicht ins System-Temp). Antwort JSON.
func (m *module) uploadDownload(w http.ResponseWriter, r *http.Request) {
	if m.cat == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": msgUnavailable})
		return
	}
	productID := pathID(r)
	p, err := m.cat.product(r.Context(), productID)
	if errors.Is(err, errNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Das Produkt gibt es nicht mehr."})
		return
	}
	if err != nil {
		slog.Error("shop: Produkt", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": msgInternal})
		return
	}
	if p.Type != TypeDigital {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dateien gibt es nur bei Download-Produkten."})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxDownloadBytes+64<<10)
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Ungültige Anfrage – bitte die Datei über das Formular hochladen."})
		return
	}
	var variantID int64
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": uploadErr(err)})
			return
		}
		switch part.FormName() {
		case "variant_id":
			b, _ := io.ReadAll(io.LimitReader(part, 21))
			variantID, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
			if variantID < 0 {
				variantID = 0
			}
		case "file":
			name := cleanFileName(part.FileName())
			key, size, sum, err := m.storeFile(part)
			if err != nil {
				var in inputError
				if errors.As(err, &in) {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": string(in)})
					return
				}
				if msg := uploadErr(err); msg != msgUploadBroken {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
					return
				}
				slog.Error("shop: Download speichern", "err", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Die Datei konnte nicht gespeichert werden. Bitte später erneut versuchen."})
				return
			}
			id, err := m.cat.addDownload(r.Context(), download{ProductID: productID, VariantID: variantID, Key: key, Name: name, Size: size, SHA256: sum})
			if err != nil {
				m.removeFiles([]string{key})
				var in inputError
				if errors.As(err, &in) {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": string(in)})
					return
				}
				slog.Error("shop: Download eintragen", "err", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": msgInternal})
				return
			}
			writeJSON(w, http.StatusCreated, map[string]any{"id": id, "name": name, "size": formatBytes(size), "sha256": sum})
			return
		}
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Bitte eine Datei auswählen."})
}

const msgUploadBroken = "Der Upload wurde unterbrochen. Bitte erneut versuchen – bei großen Dateien begrenzt manchmal der Webhoster Größe oder Dauer eines Uploads."

// uploadErr: Grenze überschritten oder Verbindung abgebrochen (z. B. weil der
// Hoster im CGI-Betrieb kleinere Grenzen setzt).
func uploadErr(err error) string {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) || errors.Is(err, errTooLarge) {
		return string(errTooLarge)
	}
	return msgUploadBroken
}

// formatBytes: deutsche Schreibweise, z. B. „1,4 MB“.
func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return strings.Replace(fmt.Sprintf("%.1f MB", float64(n)/(1<<20)), ".", ",", 1)
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", (n+512)>>10)
	}
	return fmt.Sprintf("%d Bytes", n)
}
