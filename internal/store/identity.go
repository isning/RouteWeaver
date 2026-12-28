package store

import (
	"database/sql"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"routeweaver/internal/auth"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"time"
)

type Account struct {
	Retired                bool      `json:"retired,omitempty"`
	PasswordChangeRequired bool      `json:"passwordChangeRequired,omitempty"`
	ID                     string    `json:"id"`
	Name                   string    `json:"name"`
	Email                  string    `json:"email,omitempty"`
	Username               string    `json:"username"`
	Role                   string    `json:"role"`
	PasswordHash           []byte    `json:"passwordHash"`
	Disabled               bool      `json:"disabled"`
	TOTPSecret             string    `json:"totpSecret,omitempty"`
	PendingTOTPSecret      string    `json:"pendingTotpSecret,omitempty"`
	PendingTOTPExpires     time.Time `json:"pendingTotpExpires,omitempty"`
	LastTOTPStep           int64     `json:"lastTotpStep"`
}
type Session struct {
	ID        string    `json:"id,omitempty"`
	Digest    string    `json:"digest"`
	AccountID string    `json:"accountId"`
	CSRFToken string    `json:"csrfToken"`
	ExpiresAt time.Time `json:"expiresAt"`
}
type Invite struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Email      string     `json:"email"`
	Role       string     `json:"role"`
	GroupID    string     `json:"groupId,omitempty"`
	Digest     string     `json:"digest"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	RedeemedAt *time.Time `json:"redeemedAt,omitempty"`
}

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.@+-]{2,127}$`)

func (s *Store) EnsureAdmin(username, password string) error {
	if !usernamePattern.MatchString(username) {
		return fmt.Errorf("invalid username")
	}
	hash, e := auth.HashPassword(password)
	if e != nil {
		return e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var id string
	e = tx.QueryRow(`SELECT account_id FROM identities WHERE username=?`, username).Scan(&id)
	if e == nil {
		return nil
	}
	if e != sql.ErrNoRows {
		return e
	}
	var hasAccounts int
	if e = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM records WHERE kind='accounts')`).Scan(&hasAccounts); e != nil {
		return e
	}
	if hasAccounts != 0 {
		return fmt.Errorf("bootstrap only allowed before any local accounts exist")
	}
	a := Account{ID: "admin", Name: "Administrator", Username: username, Role: "admin", PasswordHash: hash}
	if e = s.createAccountTx(tx, a, nil); e != nil {
		return e
	}
	return tx.Commit()
}

var ErrRegistrationClosed = fmt.Errorf("registration closed")

func (s *Store) createAccount(a Account, invite *Invite) error {
	tx, e := s.beginWriteTx()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = s.createAccountTx(tx, a, invite); e != nil {
		return e
	}
	return tx.Commit()
}

func (s *Store) createAccountTx(tx *sql.Tx, a Account, invite *Invite) error {
	var e error
	if invite != nil {
		var settings struct {
			Registration string `json:"registration"`
		}
		if err := s.getTx(tx, "settings", "platform", &settings); err != nil && err != ErrNotFound {
			return err
		}
		if settings.Registration == "closed" {
			return ErrRegistrationClosed
		}
		if !time.Now().Before(invite.ExpiresAt) {
			return fmt.Errorf("invite invalid or expired")
		}
		if e = s.compareRecordsTx(tx, []RecordCompare{{Kind: "invites", ID: invite.Digest, Expected: *invite}}, nil); e != nil {
			return fmt.Errorf("invite invalid or expired")
		}
	}
	if _, e = tx.Exec(`INSERT INTO identities(username,account_id) VALUES(?,?)`, a.Username, a.ID); e != nil {
		return fmt.Errorf("username unavailable")
	}
	put := func(k, id string, v any) error {
		return s.putTx(tx, k, id, v)
	}
	if e = put("accounts", a.ID, a); e != nil {
		return e
	}
	if e = put("users", a.ID, domain.User{ID: a.ID, Name: a.Name, Email: a.Email, Enabled: true}); e != nil {
		return e
	}
	if invite != nil {
		if invite.GroupID != "" {
			var group service.Group
			if err := s.getTx(tx, "user-groups", invite.GroupID, &group); err == nil {
				if !slices.Contains(group.MemberIDs, a.ID) {
					group.MemberIDs = append(group.MemberIDs, a.ID)
					if e = put("user-groups", group.ID, group); e != nil {
						return e
					}
				}
			} else if err != ErrNotFound {
				return err
			}
		}
		accepted := *invite
		now := time.Now().UTC()
		accepted.RedeemedAt = &now
		if e = put("invites", accepted.Digest, accepted); e != nil {
			return e
		}
	}
	return nil
}
func NormalizeInviteEmail(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n") {
		return "", invalidInputf("valid email required")
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || addr.Name != "" || addr.Address != trimmed {
		return "", invalidInputf("valid email required")
	}
	parts := strings.Split(addr.Address, "@")
	if len(parts) != 2 || parts[0] == "" || !strings.Contains(parts[1], ".") || strings.HasPrefix(parts[1], ".") || strings.HasSuffix(parts[1], ".") {
		return "", invalidInputf("valid email required")
	}
	return strings.ToLower(addr.Address), nil
}

func prepareInvite(name, email, role, groupID string, expires time.Time) (Invite, string, error) {
	name = strings.TrimSpace(name)
	normEmail, err := NormalizeInviteEmail(email)
	if err != nil {
		return Invite{}, "", err
	}
	if name == "" || (role != "user" && role != "admin") || !expires.After(time.Now()) {
		return Invite{}, "", invalidInputf("name, valid email, valid role and future expiry required")
	}
	token, e := auth.Token()
	if e != nil {
		return Invite{}, "", e
	}
	id, e := auth.Token()
	if e != nil {
		return Invite{}, "", e
	}
	v := Invite{ID: id, Name: name, Email: normEmail, Role: role, GroupID: strings.TrimSpace(groupID), Digest: auth.Digest(token), ExpiresAt: expires}
	return v, token, nil
}

func (s *Store) CreateInvite(name, email, role string, expires time.Time, groupID ...string) (Invite, string, error) {
	gid := ""
	if len(groupID) > 0 {
		gid = strings.TrimSpace(groupID[0])
	}
	v, token, err := prepareInvite(name, email, role, gid, expires)
	if err != nil {
		return Invite{}, "", err
	}
	if err = s.Put("invites", v.Digest, v); err != nil {
		return Invite{}, "", err
	}
	return v, token, nil
}

type InviteBatchRecipient struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type InviteReceipt struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	GroupID   string    `json:"groupId,omitempty"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

const MaxInviteBatch = 100

// CreateInviteBatch writes every invitation and its audit entry together.
func (s *Store) CreateInviteBatch(actor string, recipients []InviteBatchRecipient, role string, expires time.Time, groupID ...string) ([]InviteReceipt, error) {
	gid := ""
	if len(groupID) > 0 {
		gid = strings.TrimSpace(groupID[0])
	}
	if actor == "" || len(recipients) < 1 || len(recipients) > MaxInviteBatch {
		return nil, invalidInputf("invalid invitation batch")
	}
	receipts := make([]InviteReceipt, 0, len(recipients))
	compares := make([]RecordCompare, 0, 2*len(recipients))
	writes := make([]RecordWrite, 0, 2*len(recipients))
	now := time.Now().UTC()
	for _, rec := range recipients {
		invite, token, err := prepareInvite(rec.Name, rec.Email, role, gid, expires)
		if err != nil {
			return nil, err
		}
		auditID := "invite-" + invite.ID
		compares = append(compares, RecordCompare{Kind: "invites", ID: invite.Digest}, RecordCompare{Kind: "audit", ID: auditID})
		writes = append(writes,
			RecordWrite{Kind: "invites", ID: invite.Digest, Value: invite},
			RecordWrite{Kind: "audit", ID: auditID, Value: AuditEvent{auditID, actor, "invite.created", invite.ID, now}},
		)
		receipts = append(receipts, InviteReceipt{ID: invite.ID, Name: invite.Name, Email: invite.Email, Role: invite.Role, GroupID: invite.GroupID, Token: token, ExpiresAt: invite.ExpiresAt})
	}
	if err := s.CompareAndPutRecords(compares, writes); err != nil {
		return nil, err
	}
	return receipts, nil
}

func (s *Store) AcceptInvite(token, username, password string) (Account, error) {
	if !usernamePattern.MatchString(username) {
		return Account{}, fmt.Errorf("invalid username")
	}
	hash, e := auth.HashPassword(password)
	if e != nil {
		return Account{}, e
	}
	id, e := auth.Token()
	if e != nil {
		return Account{}, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var inv Invite
	digest := auth.Digest(token)
	if e = s.get("invites", digest, &inv); e != nil || inv.RedeemedAt != nil || !time.Now().Before(inv.ExpiresAt) {
		return Account{}, fmt.Errorf("invite invalid or expired")
	}
	a := Account{ID: "u_" + id, Name: inv.Name, Email: inv.Email, Username: username, Role: inv.Role, PasswordHash: hash}
	if e = s.createAccount(a, &inv); e != nil {
		return Account{}, e
	}
	return a, nil
}

// ErrMFARequired is returned only after the password is verified, without creating a session.
var ErrMFARequired = fmt.Errorf("invalid credentials")

// Password verification stays outside the SQLite writer reservation. Every
// caller must compare expected inside its eventual security-state transaction.
func (s *Store) authenticate(username, password, totp string, now time.Time) (account, expected Account, err error) {
	s.mu.Lock()
	var id string
	e := s.db.QueryRow(`SELECT account_id FROM identities WHERE username=?`, username).Scan(&id)
	var a Account
	if e == nil {
		e = s.get("accounts", id, &a)
	}
	s.mu.Unlock()
	passwordOK := auth.CheckPassword(a.PasswordHash, password)
	if e != nil || a.Disabled || a.Retired || !passwordOK {
		return Account{}, Account{}, fmt.Errorf("invalid credentials")
	}
	expected = a
	if a.TOTPSecret != "" {
		if totp == "" {
			return Account{}, Account{}, ErrMFARequired
		}
		step, valid := auth.MatchTOTPStep(a.TOTPSecret, totp, now)
		if !valid || step <= a.LastTOTPStep {
			return Account{}, Account{}, fmt.Errorf("invalid credentials")
		}
		a.LastTOTPStep = step
	}
	return a, expected, nil
}
func (s *Store) Authenticate(username, password, code string, now time.Time) (Account, error) {
	a, expected, e := s.authenticate(username, password, code, now)
	if e != nil {
		return a, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e = s.updateAuthenticatedAccount(expected, a)
	return a, e
}
func (s *Store) Login(username, password, code string, now time.Time) (Account, Session, string, error) {
	a, expected, e := s.authenticate(username, password, code, now)
	if e != nil {
		return a, Session{}, "", e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	session, token, e := s.commitSession(expected, a, now, false)
	return a, session, token, e
}
func (s *Store) NewSession(a Account, now time.Time) (Session, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.Disabled || a.Retired {
		return Session{}, "", ErrCredentials
	}
	return s.commitSession(a, a, now, false)
}

// updateAuthenticatedAccount fences password/MFA verification against a
// concurrent step consumption, disablement or enrollment on another handle.
func (s *Store) updateAuthenticatedAccount(expected, a Account) error {
	tx, err := s.beginWriteTx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.compareRecordsTx(tx, []RecordCompare{{Kind: "accounts", ID: a.ID, Expected: expected}}, nil); err != nil {
		return err
	}
	if err = s.putTx(tx, "accounts", a.ID, a); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) ResolveSession(token string, now time.Time) (Account, Session, error) {
	var v Session
	var a Account
	if e := s.Get("sessions", auth.Digest(token), &v); e != nil || !now.Before(v.ExpiresAt) {
		return a, v, ErrNotFound
	}
	if e := s.Get("accounts", v.AccountID, &a); e != nil || a.Disabled || a.Retired {
		return a, v, ErrNotFound
	}
	return a, v, nil
}
