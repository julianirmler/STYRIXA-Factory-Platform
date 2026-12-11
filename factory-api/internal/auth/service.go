package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Betriebsarten (ADR-017).
const (
	EnvLocal = "local" // ohne Anmeldung, nur am eigenen Rechner
	EnvTest  = "test"  // Anmeldung Pflicht, Banner, kein Build bei Bedarf
	EnvProd  = "prod"  // Anmeldung Pflicht
)

const (
	SessionTTL     = 12 * time.Hour
	SessionFile    = "sessions.json"
	maxSessions    = 20
	LockAfter      = 5 // Fehlversuche bis zur Sperre des Kontos
	LockFor        = 15 * time.Minute
	IPLimit        = 10 // Fehlversuche je IP im Fenster
	IPWindow       = 15 * time.Minute
	maxTrackedIPs  = 10000
	maxLoginActive = 2 // gleichzeitige argon2-Rechnungen (je 64 MiB)
)

// Service hält Konto, Sitzungen und Fehlversuche. Sitzungen liegen im
// Speicher und – nur als SHA-256 der ID – in <Dir>/sessions.json, damit ein
// Neustart (Update, F.2) niemanden abmeldet. Fehlversuche liegen nur im
// Speicher: Einen Neustart kann ein Angreifer nicht auslösen.
type Service struct {
	Env     string
	Dir     string
	Account *Account
	Now     func() time.Time

	mu          sync.Mutex
	sessions    map[string]time.Time // sha256(id) hex → Ablauf
	lastStep    int64                // zuletzt angenommener TOTP-Zeitschritt
	acctFails   []time.Time
	lockedUntil time.Time
	ipFails     map[string][]time.Time
	argon       chan struct{}
}

// New lädt gespeicherte Sitzungen (abgelaufene fallen weg).
func New(env, dir string, acct *Account) *Service {
	s := &Service{Env: env, Dir: dir, Account: acct, Now: time.Now,
		sessions: map[string]time.Time{}, ipFails: map[string][]time.Time{}, argon: make(chan struct{}, maxLoginActive)}
	raw, err := os.ReadFile(filepath.Join(dir, SessionFile))
	if err == nil {
		var stored map[string]int64
		if json.Unmarshal(raw, &stored) == nil {
			now := s.Now()
			for h, exp := range stored {
				if t := time.Unix(exp, 0); t.After(now) && len(h) == 64 {
					s.sessions[h] = t
				}
			}
		}
	}
	return s
}

func hashID(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:])
}

// newSession legt eine Sitzung an und liefert die ID für das Cookie.
func (s *Service) newSession() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("factory: crypto/rand: " + err.Error())
	}
	id := base64.RawURLEncoding.EncodeToString(b)
	s.mu.Lock()
	now := s.Now()
	s.pruneLocked(now)
	for len(s.sessions) >= maxSessions { // älteste zuerst
		var oldest string
		for h, exp := range s.sessions {
			if oldest == "" || exp.Before(s.sessions[oldest]) {
				oldest = h
			}
		}
		delete(s.sessions, oldest)
	}
	s.sessions[hashID(id)] = now.Add(SessionTTL)
	s.saveLocked()
	s.mu.Unlock()
	return id
}

// Valid: Sitzung existiert und ist nicht abgelaufen.
func (s *Service) Valid(id string) bool {
	if id == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.sessions[hashID(id)]
	return ok && exp.After(s.Now())
}

// endSession löscht die Sitzung (Abmelden).
func (s *Service) endSession(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := hashID(id)
	if _, ok := s.sessions[h]; ok {
		delete(s.sessions, h)
		s.saveLocked()
	}
}

func (s *Service) pruneLocked(now time.Time) {
	for h, exp := range s.sessions {
		if !exp.After(now) {
			delete(s.sessions, h)
		}
	}
}

func (s *Service) saveLocked() {
	if s.Dir == "" {
		return
	}
	out := make(map[string]int64, len(s.sessions))
	for h, exp := range s.sessions {
		out[h] = exp.Unix()
	}
	raw, _ := json.Marshal(out)
	if err := writeFileAtomic(filepath.Join(s.Dir, SessionFile), raw); err != nil {
		slog.Warn("auth: sessions not saved", "err", err)
	}
}

var errBlocked = errors.New("blocked")

// reserve prüft Sperre und Rate-Limit und zählt den Versuch vorab als
// Fehlversuch – so können parallele Anfragen die Grenze nicht überholen.
// release(true) nimmt ihn bei Erfolg zurück.
func (s *Service) reserve(ip string) (release func(ok bool), err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	if now.Before(s.lockedUntil) {
		return nil, errBlocked
	}
	s.acctFails = recent(s.acctFails, now, LockFor)
	fails := recent(s.ipFails[ip], now, IPWindow)
	if len(fails) >= IPLimit {
		s.ipFails[ip] = fails
		return nil, errBlocked
	}
	if len(s.ipFails) >= maxTrackedIPs {
		s.pruneIPsLocked(now)
	}
	s.ipFails[ip] = append(fails, now)
	s.acctFails = append(s.acctFails, now)
	if len(s.acctFails) >= LockAfter {
		s.lockedUntil = now.Add(LockFor)
		s.acctFails = nil
	}
	return func(ok bool) {
		if !ok {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.acctFails = nil
		s.lockedUntil = time.Time{}
		if f := s.ipFails[ip]; len(f) > 0 {
			s.ipFails[ip] = f[:len(f)-1]
		}
	}, nil
}

func (s *Service) pruneIPsLocked(now time.Time) {
	for ip, f := range s.ipFails {
		if f = recent(f, now, IPWindow); len(f) == 0 {
			delete(s.ipFails, ip)
		} else {
			s.ipFails[ip] = f
		}
	}
	if len(s.ipFails) < maxTrackedIPs {
		return
	}
	// Notbremse gegen sehr viele Adressen: die ältesten Einträge verwerfen.
	type e struct {
		ip   string
		last time.Time
	}
	all := make([]e, 0, len(s.ipFails))
	for ip, f := range s.ipFails {
		all = append(all, e{ip, f[len(f)-1]})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].last.Before(all[j].last) })
	for _, x := range all[:len(all)/2] {
		delete(s.ipFails, x.ip)
	}
}

func recent(ts []time.Time, now time.Time, window time.Duration) []time.Time {
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= window {
		i++
	}
	return append([]time.Time(nil), ts[i:]...)
}

// check prüft Name, Passwort und Code. Alle drei werden immer geprüft
// (gleiche Zeit); der TOTP-Zeitschritt wird nur bei vollem Erfolg verbraucht.
func (s *Service) check(name, password, code string) bool {
	a := s.Account
	nameOK := subtle.ConstantTimeCompare([]byte(name), []byte(a.Name)) == 1
	pwOK := VerifyPassword(a.Hash, password)
	s.mu.Lock()
	defer s.mu.Unlock()
	step, codeOK := matchTOTP(a.TOTPSecret, normalizeCode(code), s.Now(), s.lastStep)
	if nameOK && pwOK && codeOK {
		s.lastStep = step
		return true
	}
	return false
}
