package web

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// owner is who ADMIN_TOKEN belongs to. Only the owner adds and removes admins.
const owner = "owner"

var adminName = regexp.MustCompile(`^[a-z0-9._-]{2,40}$`)

type adminKey struct{}

// who is the admin behind a request, or empty.
func who(r *http.Request) string {
	name, _ := r.Context().Value(adminKey{}).(string)
	return name
}

func (a *App) adminOnly(h handler) handler {
	want := sha256.Sum256([]byte(a.cfg.AdminToken))
	return func(w http.ResponseWriter, r *http.Request) error {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		got := sha256.Sum256([]byte(token))
		name := owner
		if !ok || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			err := a.db.QueryRow(r.Context(), `select name from admins where token_hash = $1`, got[:]).Scan(&name)
			if errors.Is(err, pgx.ErrNoRows) {
				// Only wrong tokens count, so a busy admin is never slowed down.
				if !a.limits.admin.allow(a.clientIP(r)) {
					return errTooMany
				}
				return userError{http.StatusUnauthorized, "That admin token is not right"}
			}
			if err != nil {
				return err
			}
		}
		return h(w, r.WithContext(context.WithValue(r.Context(), adminKey{}, name)))
	}
}

func ownerOnly(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		if who(r) != owner {
			return userError{http.StatusForbidden, "Only the owner can add or remove admins"}
		}
		return h(w, r)
	}
}

// listAdmins also gives the latest changes and who made them.
func (a *App) listAdmins(w http.ResponseWriter, r *http.Request) error {
	type person struct {
		Name  string    `json:"name"`
		Since time.Time `json:"since"`
	}
	type change struct {
		Who    string    `json:"who"`
		Action string    `json:"action"`
		Target string    `json:"target"`
		At     time.Time `json:"at"`
	}
	rows, err := a.db.Query(r.Context(), `select name, created_at from admins order by name`)
	if err != nil {
		return err
	}
	people, err := pgx.CollectRows(rows, pgx.RowToStructByPos[person])
	if err != nil {
		return err
	}
	rows, err = a.db.Query(r.Context(), `select who, action, coalesce(
			(select title from campaigns c where c.id::text = l.target), (select domain from publishers p where p.id::text = l.target), target),
		created_at from audit_log l order by id desc limit 50`)
	if err != nil {
		return err
	}
	changes, err := pgx.CollectRows(rows, pgx.RowToStructByPos[change])
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]any{"me": who(r), "admins": emptyNotNull(people), "changes": emptyNotNull(changes)})
}

// addAdmin shows the new token once. For a name that exists it replaces the token.
func (a *App) addAdmin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	if !adminName.MatchString(in.Name) || in.Name == owner {
		return bad("Use 2 to 40 small letters, digits, dots or dashes for the name, and not \"owner\"")
	}
	token, hash := newToken()
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `insert into admins (name, token_hash) values ($1, $2)
			on conflict (name) do update set token_hash = excluded.token_hash`, in.Name, hash); err != nil {
			return err
		}
		return a.audit(r, tx, "add_admin", in.Name, nil)
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]string{"token": token})
}

func (a *App) removeAdmin(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("name")
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `delete from admins where name = $1`, name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotFound
		}
		return a.audit(r, tx, "remove_admin", name, nil)
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}
