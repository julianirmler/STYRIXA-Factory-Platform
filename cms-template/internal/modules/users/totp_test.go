package users

import (
	"strings"
	"testing"
	"time"
)

// Abnahme 4.4: Testvektoren aus RFC 6238, Anhang B (SHA-1, 8 Stellen).
func TestTOTPRFC6238(t *testing.T) {
	key := []byte("12345678901234567890")
	for _, tc := range []struct {
		unix int64
		want string
	}{
		{59, "94287082"},
		{1111111109, "07081804"},
		{1111111111, "14050471"},
		{1234567890, "89005924"},
		{2000000000, "69279037"},
		{20000000000, "65353130"},
	} {
		step := totpStep(time.Unix(tc.unix, 0))
		if got := hotp(key, uint64(step), 8); got != tc.want {
			t.Errorf("T=%d: %s, erwartet %s", tc.unix, got, tc.want)
		}
		// 6 Stellen = dieselbe Zahl modulo 10^6 (RFC 4226, 5.3).
		if got := hotp(key, uint64(step), 6); got != tc.want[2:] {
			t.Errorf("T=%d (6 Stellen): %s, erwartet %s", tc.unix, got, tc.want[2:])
		}
	}
}

// Testwerte aus RFC 4226, Anhang D (HOTP, 6 Stellen).
func TestHOTPRFC4226(t *testing.T) {
	want := []string{"755224", "287082", "359152", "969429", "338314", "254676", "287922", "162583", "399871", "520489"}
	for i, w := range want {
		if got := hotp([]byte("12345678901234567890"), uint64(i), 6); got != w {
			t.Errorf("Zähler %d: %s, erwartet %s", i, got, w)
		}
	}
}

func TestMatchTOTP(t *testing.T) {
	key := []byte("12345678901234567890")
	now := time.Unix(1111111111, 0)
	step := totpStep(now)
	code := hotp(key, uint64(step), 6)
	for _, tc := range []struct {
		name     string
		code     string
		at       time.Time
		last     int64
		wantStep int64
		ok       bool
	}{
		{"aktuell", code, now, 0, step, true},
		{"30 s später (±1)", code, now.Add(30 * time.Second), 0, step, true},
		{"30 s früher (±1)", code, now.Add(-30 * time.Second), 0, step, true},
		{"60 s später", code, now.Add(60 * time.Second), 0, 0, false},
		{"schon verwendet", code, now, step, 0, false},
		{"falsch", "000000", now, 0, 0, false},
		{"zu kurz", code[:5], now, 0, 0, false},
		{"leer", "", now, 0, 0, false},
	} {
		s, ok := matchTOTP(key, tc.code, tc.at, tc.last)
		if ok != tc.ok || s != tc.wantStep {
			t.Errorf("%s: %d %v, erwartet %d %v", tc.name, s, ok, tc.wantStep, tc.ok)
		}
	}
}

func TestOtpauthURIAndSecrets(t *testing.T) {
	s := newSecret()
	if len(s) != 20 {
		t.Fatalf("Schlüssel %d Byte, erwartet 20 (160 Bit)", len(s))
	}
	u := otpauthURI("Tischlerei Muster", "a@b.at", []byte("12345678901234567890"))
	want := "otpauth://totp/Tischlerei%20Muster:a@b.at?algorithm=SHA1&digits=6&issuer=Tischlerei+Muster&period=30&secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if u != want {
		t.Errorf("URI\n%s\nerwartet\n%s", u, want)
	}
	codes := newRecoveryCodes()
	seen := map[string]bool{}
	for _, c := range codes {
		n := normalizeRecovery(c)
		if n == "" || seen[n] || normalizeRecovery(strings.ToUpper(c)) != n {
			t.Errorf("Code %q ungültig oder doppelt", c)
		}
		seen[n] = true
	}
	if len(codes) != 10 || normalizeRecovery("abc") != "" || normalizeRecovery("abcde-fghi1") != "" {
		t.Error("Prüfung der Wiederherstellungscodes")
	}
}
