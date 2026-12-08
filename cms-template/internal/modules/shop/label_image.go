package shop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
)

// Garantielabel als JPEG für das PDF (Session 5.6, ADR-001): Der Browser
// zeichnet das ausgefüllte SVG beim Öffnen des Produkts auf ein Canvas und lädt
// das JPEG hoch. Der Server prüft nur Kopf und Seitenverhältnis – keine
// Bildverarbeitung – und legt es inhaltsadressiert ab.

const (
	maxLabelBytes  = 2 << 20
	minLabelWidth  = 1000             // px; bei 296 pt Breite im PDF ≈ 245 dpi
	labelAspect    = 283.46 / 269.29  // Höhe/Breite der Vorlage
	labelPixelW    = 1400             // Breite, in der der Browser zeichnet
	headerLabelSrc = "X-Label-Source" // Werte, aus denen das Bild entstand
)

// adminLabelSVG liefert das volle Label auch für Entwürfe (Admin, Rolle Editor).
func (m *module) adminLabelSVG(w http.ResponseWriter, r *http.Request) {
	if m.cat == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	p, err := m.cat.product(r.Context(), pathID(r))
	years, ok := labelYears(p.Warranty)
	if errors.Is(err, errNotFound) || err == nil && (p.Type != TypePhysical || !ok) {
		http.NotFound(w, r)
		return
	}
	var out []byte
	if err == nil {
		out, err = labelBytes(p, years, false)
	}
	// Feste Pixelgröße, damit alle Browser das SVG gleich groß auf das Canvas
	// zeichnen (ohne width/height scheitert Firefox an drawImage).
	out = bytes.Replace(out, []byte("<svg "), []byte(fmt.Sprintf(`<svg width="%d" height="%d" `, labelPixelW, int(math.Round(labelPixelW*labelAspect)))), 1)
	if err != nil {
		slog.Error("shop: Garantielabel", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Security-Policy", svgCSP)
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(out)
}

// uploadLabelJPEG nimmt das Browser-JPEG an (Rohdaten im Body, CSRF-Header).
func (m *module) uploadLabelJPEG(w http.ResponseWriter, r *http.Request) {
	if m.cat == nil || m.d.DataDir == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": msgUnavailable})
		return
	}
	ctx := r.Context()
	p, err := m.cat.product(ctx, pathID(r))
	if errors.Is(err, errNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Das Produkt gibt es nicht mehr."})
		return
	}
	if err != nil {
		slog.Error("shop: Produkt", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": msgInternal})
		return
	}
	src := labelSource(p)
	if src == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dieses Produkt hat kein Garantielabel."})
		return
	}
	if r.URL.Query().Get("src") != src {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Die Garantieangaben haben sich geändert – bitte die Seite neu laden."})
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLabelBytes))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "Das Bild ist zu groß."})
		return
	}
	if err := checkLabelJPEG(data); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	sum, err := m.storeLabel(data)
	if err == nil {
		err = m.saveLabelRef(ctx, p.ID, sum, src)
	}
	if err != nil {
		slog.Error("shop: Garantielabel speichern", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": msgInternal})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ok": "Garantielabel-Bild gespeichert."})
}

var errLabelImage = inputError("Das Bild ist kein passendes Garantielabel-JPEG.")

// checkLabelJPEG: JPEG mit drei Kanälen, Mindestbreite, Seitenverhältnis der Vorlage.
func checkLabelJPEG(b []byte) error {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.ColorModel != color.YCbCrModel || cfg.Width < minLabelWidth {
		return errLabelImage
	}
	if ratio := float64(cfg.Height) / float64(cfg.Width); math.Abs(ratio-labelAspect) > 0.02 {
		return errLabelImage
	}
	return nil
}

// storeLabel legt das Bild unter <data>/shop-labels/<sha256>.jpg (0600) ab.
func (m *module) storeLabel(data []byte) (string, error) {
	h := sha256.Sum256(data)
	sum := hex.EncodeToString(h[:])
	dir := filepath.Join(m.d.DataDir, labelDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, sum+".jpg")
	if _, err := os.Stat(dst); err == nil {
		return sum, nil
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return "", err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	return sum, os.Rename(tmp.Name(), dst)
}

func (m *module) saveLabelRef(ctx context.Context, id int64, sum, src string) error {
	_, err := m.d.DB.ExecContext(ctx, `UPDATE shop_products SET label_jpeg = ?, label_src = ? WHERE id = ?`, sum, src, id)
	return err
}

// missingLabelImages zählt aktive Waren mit Garantielabel ohne passendes Bild.
func (m *module) missingLabelImages(ctx context.Context) (int, error) {
	rows, err := m.d.DB.QueryContext(ctx, `SELECT product_type, warranty_months, warranty_brand, warranty_model, label_src
		FROM shop_products WHERE status = ? AND product_type = ? AND warranty_months > ?`, StatusActive, TypePhysical, labelWarrantyMin)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var p Product
		if err := rows.Scan(&p.Type, &p.Warranty, &p.WarrantyBr, &p.WarrantyMod, &p.LabelSrc); err != nil {
			return 0, err
		}
		if src := labelSource(p); src != "" && p.LabelSrc != src {
			n++
		}
	}
	return n, rows.Err()
}
