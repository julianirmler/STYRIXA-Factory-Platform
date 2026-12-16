package users

import (
	"context"
	"database/sql"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Admin-Seiten: Benutzerliste (nur Admins), Aktivitätsprotokoll (nur Admins)
// und die eigene Zwei-Faktor-Anmeldung (alle Rollen mit Admin-Zugang).

const (
	msgInternal = "Interner Fehler – bitte später erneut versuchen."
	maxForm     = 16 << 10

	actInvited        = "user_invited"
	actInviteRenewed  = "invite_renewed"
	actRoleChanged    = "role_changed"
	actDeleted        = "user_deleted"
	act2FAEnabled     = "2fa_enabled"
	act2FADisabled    = "2fa_disabled"
	act2FAReset       = "2fa_reset"
	actRecoveryUsed   = "recovery_used"
	actRecoveryRenew  = "recovery_renewed"
	msgCodeWrong      = "Der Code ist falsch oder abgelaufen. Bitte den aktuellen Code aus der App eingeben."
	msgSelf           = "Das eigene Konto bitte nicht hier ändern."
	msgAdminNeeds2FA  = "Für Administratoren ist die Zwei-Faktor-Anmeldung Pflicht."
	msgBadEmail       = "Bitte eine gültige E-Mail-Adresse angeben."
	msgUserNotFound   = "Das Konto gibt es nicht."
	msgInviteMailSent = "Die Einladung wurde per E-Mail verschickt. Der Link gilt 7 Tage."
)

var actionLabels = map[string]string{
	core.ActLogin:            "Angemeldet",
	core.ActLogout:           "Abgemeldet",
	core.ActLoginFailed2F:    "Falscher Bestätigungscode",
	core.ActPasswordReset:    "Passwort neu festgelegt",
	actInvited:               "Benutzer eingeladen",
	actInviteRenewed:         "Einladung erneuert",
	actRoleChanged:           "Rolle geändert",
	actDeleted:               "Benutzer gelöscht",
	act2FAEnabled:            "2FA eingerichtet",
	act2FADisabled:           "2FA abgeschaltet",
	act2FAReset:              "2FA zurückgesetzt",
	actRecoveryUsed:          "Wiederherstellungscode verwendet",
	actRecoveryRenew:         "Neue Wiederherstellungscodes",
	core.ActPrivacyExport:    "Datenauskunft erstellt",
	core.ActPrivacyAnonymize: "Daten anonymisiert",
}

func trimCode(s string) string { return strings.Join(strings.Fields(s), "") }

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func ignoreNoRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func fmtTime(unix int64) string { return time.Unix(unix, 0).Format("02.01.2006 15:04") }

func (m *module) ready(w http.ResponseWriter) bool {
	if m.d.DB == nil || m.d.Admin == nil {
		http.Error(w, "Diese Seite ist noch nicht verfügbar.", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (m *module) internal(w http.ResponseWriter, what string, err error) {
	slog.Error("users: "+what, "err", err) // nie Schlüssel oder Codes
	http.Error(w, msgInternal, http.StatusInternalServerError)
}

func parseForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxForm)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Ungültiges Formular.", http.StatusBadRequest)
		return false
	}
	return true
}

// ---- Benutzerliste ----

type roleOption struct{ ID, Label string }

type userRow struct {
	ID        int64
	Email     string
	Role      string
	RoleLabel string
	TwoFA     bool
	LastLogin string
	Self      bool
}

type listView struct {
	Users  []userRow
	Roles  []roleOption
	Error  string
	Notice string
	Link   string // Einladungslink, nur einmal angezeigt
	Email  string // Formularwert nach Fehler
	Role   string
}

func roleOptions() []roleOption {
	var out []roleOption
	for _, r := range core.Roles {
		out = append(out, roleOption{r, core.RoleLabel(r)})
	}
	return out
}

func (m *module) renderList(w http.ResponseWriter, r *http.Request, code int, v listView) {
	ctx := r.Context()
	me, _ := core.CurrentUser(ctx)
	rows, err := m.d.DB.QueryContext(ctx, `SELECT u.id, u.email, u.role,
		EXISTS (SELECT 1 FROM users_totp t WHERE t.user_id = u.id AND t.confirmed_at IS NOT NULL),
		(SELECT max(at) FROM users_activity a WHERE a.user_id = u.id AND a.action = 'login')
		FROM core_users u ORDER BY u.email`)
	if err != nil {
		m.internal(w, "Benutzer", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var u userRow
		var last sql.NullInt64
		if err := rows.Scan(&u.ID, &u.Email, &u.Role, &u.TwoFA, &last); err != nil {
			m.internal(w, "Benutzer", err)
			return
		}
		u.RoleLabel, u.Self = core.RoleLabel(u.Role), u.ID == me
		if last.Valid {
			u.LastLogin = fmtTime(last.Int64)
		}
		v.Users = append(v.Users, u)
	}
	if err := rows.Err(); err != nil {
		m.internal(w, "Benutzer", err)
		return
	}
	v.Roles = roleOptions()
	if v.Role == "" {
		v.Role = core.RoleEditor
	}
	m.d.Admin.Render(w, r, code, core.AdminPage{Title: "Benutzer", Template: "users/list.html", Data: v})
}

func (m *module) list(w http.ResponseWriter, r *http.Request) {
	if m.ready(w) {
		m.renderList(w, r, http.StatusOK, listView{})
	}
}

func validEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && len(s) <= 254 && !strings.ContainsAny(s, "\r\n")
}

func (m *module) invite(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w) || !parseForm(w, r) {
		return
	}
	ctx := r.Context()
	email, role := strings.TrimSpace(r.PostFormValue("email")), r.PostFormValue("role")
	v := listView{Email: email, Role: role}
	switch {
	case !validEmail(email):
		v.Error = msgBadEmail
	case !core.ValidRole(role):
		v.Error = core.ErrBadRole.Error()
	}
	if v.Error != "" {
		m.renderList(w, r, http.StatusBadRequest, v)
		return
	}
	id, err := core.CreateInvitedUser(ctx, m.d.DB, email, role)
	if errors.Is(err, core.ErrEmailTaken) {
		v.Error = err.Error()
		m.renderList(w, r, http.StatusBadRequest, v)
		return
	}
	if err != nil {
		m.internal(w, "Einladung", err)
		return
	}
	me, _ := core.CurrentUser(ctx)
	m.LogActivity(ctx, me, actInvited, email+" ("+core.RoleLabel(role)+")")
	m.renderList(w, r, http.StatusOK, m.sendInvite(ctx, id, email))
}

// sendInvite erzeugt den Link und verschickt ihn, wenn SMTP eingerichtet ist;
// sonst sieht ihn der Admin einmal zum Weitergeben.
func (m *module) sendInvite(ctx context.Context, id int64, email string) listView {
	link, err := core.NewPasswordLink(ctx, m.d.DB, m.d.Settings, id, core.InviteTTL)
	if err != nil {
		return listView{Error: "Das Konto ist angelegt, der Link konnte aber nicht erzeugt werden: " + err.Error()}
	}
	if m.mailConfigured(ctx) {
		title, _ := m.d.Settings.Get(ctx, core.KeySiteTitle)
		body := "Hallo,\n\nfür Sie wurde ein Konto im Verwaltungsbereich von „" + title + "“ angelegt.\n\n" +
			"Über diesen Link legen Sie innerhalb von 7 Tagen einmalig Ihr Passwort fest:\n\n" + link + "\n\n" +
			"Wenn Sie damit nichts anfangen können, ignorieren Sie diese Mail.\n"
		if err := m.mailer().Send(ctx, email, "Einladung zu „"+title+"“", body); err == nil {
			return listView{Notice: msgInviteMailSent}
		} else {
			slog.Error("users: Einladungsmail", "err", err) // nie den Link loggen
		}
		return listView{Notice: "Die E-Mail konnte nicht verschickt werden. Bitte diesen Link selbst weitergeben (gilt 7 Tage, einmal verwendbar):", Link: link}
	}
	return listView{Notice: "Es ist kein Mailversand eingerichtet. Bitte diesen Link selbst weitergeben (gilt 7 Tage, einmal verwendbar):", Link: link}
}

func (m *module) mailConfigured(ctx context.Context) bool {
	if m.mail != nil {
		return true
	}
	ok, _ := core.MailConfigured(ctx, m.d.Settings)
	return ok
}

func (m *module) mailer() core.Mailer {
	if m.mail != nil {
		return m.mail
	}
	if m.d.Mail != nil {
		return m.d.Mail
	}
	return core.SMTPMailer{Settings: m.d.Settings}
}

// target liest das Konto aus {id}; Admins ändern ihr eigenes Konto nicht hier.
func (m *module) target(w http.ResponseWriter, r *http.Request) (id int64, email, role string, ok bool) {
	if !m.ready(w) || !parseForm(w, r) {
		return 0, "", "", false
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		err = sql.ErrNoRows
	} else {
		err = m.d.DB.QueryRowContext(r.Context(), `SELECT email, role FROM core_users WHERE id = ?`, id).Scan(&email, &role)
	}
	if errors.Is(err, sql.ErrNoRows) {
		m.renderList(w, r, http.StatusNotFound, listView{Error: msgUserNotFound})
		return 0, "", "", false
	}
	if err != nil {
		m.internal(w, "Benutzer", err)
		return 0, "", "", false
	}
	if me, _ := core.CurrentUser(r.Context()); me == id {
		m.renderList(w, r, http.StatusBadRequest, listView{Error: msgSelf})
		return 0, "", "", false
	}
	return id, email, role, true
}

func (m *module) userError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, core.ErrLastAdmin), errors.Is(err, core.ErrBadRole):
		m.renderList(w, r, http.StatusBadRequest, listView{Error: err.Error()})
	case errors.Is(err, core.ErrNoUser):
		m.renderList(w, r, http.StatusNotFound, listView{Error: msgUserNotFound})
	default:
		m.internal(w, "Benutzer ändern", err)
	}
}

func (m *module) changeRole(w http.ResponseWriter, r *http.Request) {
	id, email, old, ok := m.target(w, r)
	if !ok {
		return
	}
	role := r.PostFormValue("role")
	if role == old {
		m.renderList(w, r, http.StatusOK, listView{})
		return
	}
	if err := core.SetUserRole(r.Context(), m.d.DB, id, role); err != nil {
		m.userError(w, r, err)
		return
	}
	me, _ := core.CurrentUser(r.Context())
	m.LogActivity(r.Context(), me, actRoleChanged, email+": "+core.RoleLabel(old)+" → "+core.RoleLabel(role))
	m.renderList(w, r, http.StatusOK, listView{Notice: "Rolle von " + email + " geändert. Das Konto wurde überall abgemeldet."})
}

func (m *module) reinvite(w http.ResponseWriter, r *http.Request) {
	id, email, _, ok := m.target(w, r)
	if !ok {
		return
	}
	if err := core.EndSessions(r.Context(), m.d.DB, id); err != nil {
		m.internal(w, "Einladung", err)
		return
	}
	me, _ := core.CurrentUser(r.Context())
	m.LogActivity(r.Context(), me, actInviteRenewed, email)
	m.renderList(w, r, http.StatusOK, m.sendInvite(r.Context(), id, email))
}

func (m *module) resetTwoFA(w http.ResponseWriter, r *http.Request) {
	id, email, _, ok := m.target(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if err := m.clearTwoFA(ctx, id); err != nil {
		m.internal(w, "2FA zurücksetzen", err)
		return
	}
	if err := core.EndSessions(ctx, m.d.DB, id); err != nil {
		m.internal(w, "2FA zurücksetzen", err)
		return
	}
	me, _ := core.CurrentUser(ctx)
	m.LogActivity(ctx, me, act2FAReset, email)
	m.renderList(w, r, http.StatusOK, listView{Notice: "Die Zwei-Faktor-Anmeldung von " + email + " wurde zurückgesetzt und das Konto abgemeldet."})
}

func (m *module) remove(w http.ResponseWriter, r *http.Request) {
	id, email, _, ok := m.target(w, r)
	if !ok {
		return
	}
	if err := core.DeleteUser(r.Context(), m.d.DB, id); err != nil {
		m.userError(w, r, err)
		return
	}
	me, _ := core.CurrentUser(r.Context())
	m.LogActivity(r.Context(), me, actDeleted, email)
	m.renderList(w, r, http.StatusOK, listView{Notice: "Das Konto " + email + " wurde gelöscht."})
}

// ---- Aktivitätsprotokoll ----

type activityRow struct {
	At, Who, Action, Target string
}

type activityView struct {
	Rows   []activityRow
	Users  []userRow
	UserID int64
	Days   int
}

func (m *module) activity(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w) {
		return
	}
	ctx := r.Context()
	v := activityView{Days: int(activityRetention / (24 * time.Hour))}
	v.UserID, _ = strconv.ParseInt(r.URL.Query().Get("user"), 10, 64)
	q := `SELECT a.at, coalesce(u.email, '#' || a.user_id), a.action, a.target
		FROM users_activity a LEFT JOIN core_users u ON u.id = a.user_id`
	args := []any{}
	if v.UserID > 0 {
		q += ` WHERE a.user_id = ?`
		args = append(args, v.UserID)
	}
	rows, err := m.d.DB.QueryContext(ctx, q+` ORDER BY a.id DESC LIMIT 300`, args...)
	if err != nil {
		m.internal(w, "Protokoll", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		var row activityRow
		if err := rows.Scan(&at, &row.Who, &row.Action, &row.Target); err != nil {
			m.internal(w, "Protokoll", err)
			return
		}
		row.At = fmtTime(at)
		if l, ok := actionLabels[row.Action]; ok {
			row.Action = l
		}
		v.Rows = append(v.Rows, row)
	}
	if err := rows.Err(); err != nil {
		m.internal(w, "Protokoll", err)
		return
	}
	urows, err := m.d.DB.QueryContext(ctx, `SELECT id, email FROM core_users ORDER BY email`)
	if err != nil {
		m.internal(w, "Protokoll", err)
		return
	}
	defer urows.Close()
	for urows.Next() {
		var u userRow
		if err := urows.Scan(&u.ID, &u.Email); err != nil {
			m.internal(w, "Protokoll", err)
			return
		}
		v.Users = append(v.Users, u)
	}
	m.d.Admin.Render(w, r, http.StatusOK, core.AdminPage{Title: "Aktivitätsprotokoll", Template: "users/activity.html", Data: v})
}

// ---- Eigene Zwei-Faktor-Anmeldung ----

type twoFAView struct {
	Enabled   bool
	Admin     bool          // Pflicht: kein Abschalten
	Forced    bool          // Admin ohne 2FA – erst einrichten
	QR        template.HTML // nur während der Einrichtung
	URI       string
	Secret    string // Base32 zum Abtippen
	Codes     []string
	CodesLeft int
	Error     string
	Notice    string
}

// setupSecret liefert den Schlüssel der laufenden Einrichtung oder legt einen
// neuen an (nach setupTTL verfällt er).
func (m *module) setupSecret(ctx context.Context, userID int64) ([]byte, error) {
	now := m.now().Unix()
	var secret []byte
	err := m.d.DB.QueryRowContext(ctx, `SELECT secret FROM users_totp WHERE user_id = ? AND confirmed_at IS NULL AND created_at > ?`,
		userID, now-int64(setupTTL/time.Second)).Scan(&secret)
	if err == nil {
		return secret, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	secret = newSecret()
	_, err = m.d.DB.ExecContext(ctx, `INSERT INTO users_totp (user_id, secret, created_at) VALUES (?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET secret = excluded.secret, created_at = excluded.created_at, last_step = 0
		WHERE users_totp.confirmed_at IS NULL`, userID, secret, now)
	return secret, err
}

func (m *module) renderTwoFA(w http.ResponseWriter, r *http.Request, code int, v twoFAView) {
	ctx := r.Context()
	uid, _ := core.CurrentUser(ctx)
	enabled, err := m.TwoFactorEnabled(ctx, uid)
	if err != nil {
		m.internal(w, "2FA", err)
		return
	}
	v.Enabled, v.Admin = enabled, core.IsAdmin(ctx)
	v.Forced = v.Admin && !enabled
	if enabled {
		if err := m.d.DB.QueryRowContext(ctx, `SELECT count(*) FROM users_recovery WHERE user_id = ? AND used_at IS NULL`, uid).Scan(&v.CodesLeft); err != nil {
			m.internal(w, "2FA", err)
			return
		}
	} else {
		secret, err := m.setupSecret(ctx, uid)
		if err != nil {
			m.internal(w, "2FA", err)
			return
		}
		var email string
		if err := m.d.DB.QueryRowContext(ctx, `SELECT email FROM core_users WHERE id = ?`, uid).Scan(&email); err != nil {
			m.internal(w, "2FA", err)
			return
		}
		issuer := "STYRIXA"
		if m.d.Settings != nil {
			if t, _ := m.d.Settings.Get(ctx, core.KeySiteTitle); strings.TrimSpace(t) != "" {
				issuer = strings.TrimSpace(t)
			}
		}
		v.URI = otpauthURI(issuer, email, secret)
		v.Secret = groupSecret(b32.EncodeToString(secret))
		q, err := qrEncode([]byte(v.URI), -1)
		if err != nil { // sehr langer Titel/E-Mail: dann nur Text zum Abtippen
			slog.Warn("users: QR-Code zu lang")
		} else {
			v.QR = q.SVG("QR-Code für die Authenticator-App")
		}
	}
	m.d.Admin.Render(w, r, code, core.AdminPage{Title: "Anmeldung & 2FA", Template: "users/twofa.html", Data: v})
}

func groupSecret(s string) string {
	var b strings.Builder
	for i, c := range s {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func (m *module) twoFA(w http.ResponseWriter, r *http.Request) {
	if m.ready(w) {
		m.renderTwoFA(w, r, http.StatusOK, twoFAView{})
	}
}

// confirmTwoFA schließt die Einrichtung mit einem gültigen Code ab und zeigt
// die Wiederherstellungscodes genau einmal.
func (m *module) confirmTwoFA(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w) || !parseForm(w, r) {
		return
	}
	ctx := r.Context()
	uid, _ := core.CurrentUser(ctx)
	codes, ok, err := m.confirm(ctx, uid, trimCode(r.PostFormValue("code")))
	if err != nil {
		m.internal(w, "2FA bestätigen", err)
		return
	}
	if !ok {
		m.renderTwoFA(w, r, http.StatusBadRequest, twoFAView{Error: msgCodeWrong})
		return
	}
	m.LogActivity(ctx, uid, act2FAEnabled, "")
	m.renderTwoFA(w, r, http.StatusOK, twoFAView{Codes: codes, Notice: "Die Zwei-Faktor-Anmeldung ist eingerichtet."})
}

func (m *module) confirm(ctx context.Context, uid int64, code string) ([]string, bool, error) {
	tx, err := m.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var secret []byte
	err = tx.QueryRowContext(ctx, `SELECT secret FROM users_totp WHERE user_id = ? AND confirmed_at IS NULL AND created_at > ?`,
		uid, m.now().Add(-setupTTL).Unix()).Scan(&secret)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	step, ok := matchTOTP(secret, code, m.now(), 0)
	if !ok {
		return nil, false, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users_totp SET confirmed_at = ?, last_step = ? WHERE user_id = ?`, m.now().Unix(), step, uid); err != nil {
		return nil, false, err
	}
	codes, err := replaceRecovery(ctx, tx, uid)
	if err != nil {
		return nil, false, err
	}
	return codes, true, tx.Commit()
}

func replaceRecovery(ctx context.Context, tx *sql.Tx, uid int64) ([]string, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM users_recovery WHERE user_id = ?`, uid); err != nil {
		return nil, err
	}
	codes := newRecoveryCodes()
	for _, c := range codes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO users_recovery (user_id, code_hash) VALUES (?, ?)`, uid, hashRecovery(normalizeRecovery(c))); err != nil {
			return nil, err
		}
	}
	return codes, nil
}

// requireCode: Änderungen an der eigenen 2FA nur mit aktuellem TOTP-Code
// (ein gestohlenes Session-Cookie reicht dafür nicht).
func (m *module) requireCode(w http.ResponseWriter, r *http.Request) (int64, bool) {
	if !m.ready(w) || !parseForm(w, r) {
		return 0, false
	}
	ctx := r.Context()
	uid, _ := core.CurrentUser(ctx)
	code := trimCode(r.PostFormValue("code"))
	ok := false
	var err error
	if isDigits(code) {
		ok, err = m.useTOTP(ctx, uid, code)
	}
	if err != nil {
		m.internal(w, "2FA", err)
		return 0, false
	}
	if !ok {
		m.renderTwoFA(w, r, http.StatusBadRequest, twoFAView{Error: msgCodeWrong})
		return 0, false
	}
	return uid, true
}

func (m *module) renewCodes(w http.ResponseWriter, r *http.Request) {
	uid, ok := m.requireCode(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := m.d.DB.BeginTx(ctx, nil)
	if err != nil {
		m.internal(w, "Wiederherstellungscodes", err)
		return
	}
	defer tx.Rollback()
	codes, err := replaceRecovery(ctx, tx, uid)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		m.internal(w, "Wiederherstellungscodes", err)
		return
	}
	m.LogActivity(ctx, uid, actRecoveryRenew, "")
	m.renderTwoFA(w, r, http.StatusOK, twoFAView{Codes: codes, Notice: "Neue Wiederherstellungscodes erzeugt – die alten gelten nicht mehr."})
}

func (m *module) disableTwoFA(w http.ResponseWriter, r *http.Request) {
	if core.IsAdmin(r.Context()) {
		if m.ready(w) {
			m.renderTwoFA(w, r, http.StatusForbidden, twoFAView{Error: msgAdminNeeds2FA})
		}
		return
	}
	uid, ok := m.requireCode(w, r)
	if !ok {
		return
	}
	if err := m.clearTwoFA(r.Context(), uid); err != nil {
		m.internal(w, "2FA abschalten", err)
		return
	}
	m.LogActivity(r.Context(), uid, act2FADisabled, "")
	m.renderTwoFA(w, r, http.StatusOK, twoFAView{Notice: "Die Zwei-Faktor-Anmeldung ist abgeschaltet."})
}

func (m *module) clearTwoFA(ctx context.Context, uid int64) error {
	tx, err := m.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM users_totp WHERE user_id = ?`, uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM users_recovery WHERE user_id = ?`, uid); err != nil {
		return err
	}
	return tx.Commit()
}
