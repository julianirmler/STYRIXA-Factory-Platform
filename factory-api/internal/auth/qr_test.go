package auth

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Komplette Matrizen gegen eine unabhängige Implementierung (testdata/qr/README.md):
// feste Masken prüfen Kodierung, Reed-Solomon, Platzierung, Format- und
// Versionsinformation; „auto“ zusätzlich die Maskenwahl nach Strafpunkten.
func TestQRReferenceMatrices(t *testing.T) {
	files, err := filepath.Glob("testdata/qr/*.txt")
	if err != nil || len(files) < 20 {
		t.Fatalf("Referenzdaten fehlen: %v", err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.SplitN(string(raw), "\n", 3)
			data, err := hex.DecodeString(lines[0])
			if err != nil {
				t.Fatal(err)
			}
			var version, mask int
			if _, err := fmtSscan(lines[1], &version, &mask); err != nil {
				t.Fatal(err)
			}
			q, err := qrEncode(data, mask)
			if err != nil {
				t.Fatal(err)
			}
			if q.size != qrSize(version) {
				t.Fatalf("Version: Größe %d, erwartet %d (V%d)", q.size, qrSize(version), version)
			}
			if got := q.String(); got != lines[2] {
				t.Errorf("Matrix weicht ab (V%d, Maske %d):\nerwartet\n%s\nbekommen\n%s", version, mask, lines[2], got)
			}
		})
	}
}

func fmtSscan(s string, v, m *int) (int, error) {
	parts := strings.Fields(s)
	var err error
	if *v, err = strconv.Atoi(parts[0]); err != nil {
		return 0, err
	}
	*m, err = strconv.Atoi(parts[1])
	return 2, err
}

// Format- und Versionsinformation aus ISO/IEC 18004 (Anhang C und D).
func TestQRFormatAndVersionBits(t *testing.T) {
	format := []string{ // Fehlerkorrektur M, Masken 0–7
		"101010000010010", "101000100100101", "101111001111100", "101101101001011",
		"100010111111001", "100000011001110", "100111110010111", "100101010100000",
	}
	for mask, want := range format {
		if got := strconv.FormatInt(int64(qrFormatBits(mask)), 2); got != want {
			t.Errorf("Formatbits M/%d: %s, erwartet %s", mask, got, want)
		}
	}
	version := map[int]string{7: "000111110010010100", 8: "001000010110111100", 9: "001001101010011001", 10: "001010010011010011"}
	for v, want := range version {
		if got := fmt.Sprintf("%018b", qrVersionBits(v)); got != want {
			t.Errorf("Versionsbits V%d: %s, erwartet %s", v, got, want)
		}
	}
}

// Reed-Solomon: „HELLO WORLD“ als 1-M im Alphanumerik-Modus (bekanntes
// Beispiel; die Codewörter sind unabhängig vom Modus).
func TestReedSolomon(t *testing.T) {
	data := []byte{32, 91, 11, 120, 209, 114, 220, 77, 67, 64, 236, 17, 236, 17, 236, 17}
	want := []byte{196, 35, 39, 119, 235, 215, 231, 226, 93, 23}
	if got := rsRemainder(data, rsDivisor(10)); !bytes.Equal(got, want) {
		t.Fatalf("Prüfbytes %v, erwartet %v", got, want)
	}
}

func TestQRLimitsAndTerminal(t *testing.T) {
	if q, err := qrEncode(bytes.Repeat([]byte("x"), 213), -1); err != nil || q.size != qrSize(10) {
		t.Fatalf("213 Byte passen in 10-M: %v", err)
	}
	if _, err := qrEncode(bytes.Repeat([]byte("x"), 214), -1); err != errQRTooLong {
		t.Fatalf("zu lang: %v", err)
	}
	q, _ := qrEncode([]byte("otpauth://totp/x?secret=ABC"), -1)
	lines := strings.Split(strings.TrimSuffix(q.Terminal(), "\n"), "\n")
	if want := (q.size + 5) / 2; len(lines) != want {
		t.Fatalf("%d Zeilen, erwartet %d", len(lines), want)
	}
	for _, l := range lines {
		if n := len([]rune(l)); n != q.size+4 {
			t.Fatalf("Zeile %d Zeichen, erwartet %d", n, q.size+4)
		}
	}
	// Ruhezone oben: erste Zeile ganz hell
	if strings.Trim(lines[0], "█") != "" {
		t.Errorf("Ruhezone fehlt: %q", lines[0])
	}
}

// Strafpunkte an kleinen Mustern (ISO/IEC 18004 Tabelle 11).
func TestQRPenalty(t *testing.T) {
	grid := func(rows ...string) *qrCode {
		q := &qrCode{size: len(rows)}
		for _, r := range rows {
			line := make([]bool, len(r))
			for i, c := range r {
				line[i] = c == '#'
			}
			q.dark = append(q.dark, line)
		}
		return q
	}
	for _, tc := range []struct {
		name string
		q    *qrCode
		want int
	}{
		// Schachbrett: keine Läufe, keine Blöcke, genau 50 % dunkel.
		{"schachbrett", grid("#.#.#.", ".#.#.#", "#.#.#.", ".#.#.#", "#.#.#.", ".#.#.#"), 0},
		// Alles hell: 6+6 Läufe à 6 (je 3+1), 25 Blöcke 2×2, 0 % dunkel liegt in „5 × k bis 5 × (k+1) %“ unter 50 % mit k = 9.
		{"hell", grid("......", "......", "......", "......", "......", "......"), 12*4 + 25*3 + 90},
	} {
		if got := tc.q.penalty(); got != tc.want {
			t.Errorf("%s: %d, erwartet %d", tc.name, got, tc.want)
		}
	}
	for line, want := range map[string]int{
		"#.###.#....":       40, // hell danach
		"....#.###.#":       40, // hell davor
		"#.###.#":           40, // Rand gilt als hell
		"##.#.###.#.#":      0,  // weder davor noch danach vier helle Module
		"#.##..#....":       0,  // kein 1:1:3:1:1
		"#.###.#.###.#....": 80, // zwei überlappende Folgen: Rand davor bzw. helle Module danach
	} {
		if got := finderPenalty(func(x int) bool { return line[x] == '#' }, len(line)); got != want {
			t.Errorf("%s: %d, erwartet %d", line, got, want)
		}
	}
}

// Die automatische Wahl nimmt die Maske mit den wenigsten Strafpunkten.
func TestQRAutoMask(t *testing.T) {
	data := []byte("otpauth://totp/STYRIXA:a%40b.at?secret=JBSWY3DPEHPK3PXP&issuer=STYRIXA")
	auto, err := qrEncode(data, -1)
	if err != nil {
		t.Fatal(err)
	}
	best := -1
	for m := 0; m < 8; m++ {
		q, _ := qrEncode(data, m)
		if p := q.penalty(); best < 0 || p < best {
			best = p
		}
		if q.String() == auto.String() && q.penalty() != best {
			t.Errorf("Maske %d gewählt, aber nicht die günstigste", m)
		}
	}
	if auto.penalty() != best {
		t.Fatalf("Strafpunkte %d, Minimum %d", auto.penalty(), best)
	}
}
