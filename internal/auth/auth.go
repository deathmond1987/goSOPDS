package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

const (
	pbkdf2Iter    = 600000
	maxPBKDF2Iter = 5000000
	CookieName    = "sopds_session"
	SessionTTL    = 14 * 24 * time.Hour
)

type StoredUser struct {
	Username     string `json:"username"`
	PasswordHash string `json:"password_hash"`
	IsAdmin      bool   `json:"is_admin"`
	IsActive     bool   `json:"is_active"`
	Created      string `json:"created"`
}

type sessionRec struct {
	Username string `json:"username"`
	Created  string `json:"created"`
	Expires  string `json:"expires"`
}

var dummySalt = []byte("sopds-timing-equalizer")

type ShelfEntry struct {
	UID      uint64 `json:"uid"`
	Readtime string `json:"readtime"`
}

func HashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, pw, salt, pbkdf2Iter, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2$sha256$%d$%s$%s",
		pbkdf2Iter,
		base64.StdEncoding.EncodeToString(salt),
		base64.StdEncoding.EncodeToString(key)), nil
}

func VerifyPassword(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 5 || parts[0] != "pbkdf2" || parts[1] != "sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[2])
	if err != nil || iter <= 0 || iter > maxPBKDF2Iter {
		return false
	}
	salt, err := base64.StdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	want, err := base64.StdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

func GetStoredUser(tx *bolt.Tx, name string) (StoredUser, bool) {
	raw := tx.Bucket([]byte("users")).Get([]byte(name))
	if raw == nil {
		return StoredUser{}, false
	}
	var u StoredUser
	if json.Unmarshal(raw, &u) != nil {
		return StoredUser{}, false
	}
	return u, true
}

func PutStoredUser(tx *bolt.Tx, u StoredUser) error {
	raw, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return tx.Bucket([]byte("users")).Put([]byte(u.Username), raw)
}

func ValidUsername(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	return !strings.ContainsAny(name, "/\x00 \t") &&
		strings.TrimSpace(name) == name
}

// EnsureUser создаёт пользователя, только если его ещё нет; существующий
// пользователь не трогается — пароль из env применяется лишь при первой
// создании (далее пароль меняется только через admin-API).
func EnsureUser(st *store.Store, username, password string, isAdmin bool) (bool, error) {
	if !ValidUsername(username) {
		return false, fmt.Errorf("invalid username")
	}
	if len(password) < 4 {
		return false, fmt.Errorf("password too short")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return false, err
	}
	created := false
	err = st.Update(func(tx *bolt.Tx) error {
		if _, ok := GetStoredUser(tx, username); ok {
			return nil
		}
		created = true
		return PutStoredUser(tx, StoredUser{
			Username: username, PasswordHash: hash,
			IsAdmin: isAdmin, IsActive: true,
			Created: store.NowRFC3339(),
		})
	})
	if err != nil {
		return false, err
	}
	return created, nil
}

func Authenticate(st *store.Store, username, password string) (StoredUser, bool) {
	var out StoredUser
	var ok bool
	_ = st.View(func(tx *bolt.Tx) error {
		u, found := GetStoredUser(tx, username)
		if !found || !u.IsActive {
			pbkdf2.Key(sha256.New, password, dummySalt, pbkdf2Iter, 32)
			return nil
		}
		if !VerifyPassword(u.PasswordHash, password) {
			return nil
		}
		out, ok = u, true
		return nil
	})
	return out, ok
}

func CreateSession(st *store.Store, username string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	now := time.Now().UTC()
	rec := sessionRec{
		Username: username,
		Created:  now.Format(time.RFC3339),
		Expires:  now.Add(SessionTTL).Format(time.RFC3339),
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return "", err
	}
	err = st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("sessions")).Put([]byte(token), raw)
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

func sessionLookup(st *store.Store, token string) (string, bool) {
	var name string
	var ok bool
	_ = st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("sessions"))
		raw := b.Get([]byte(token))
		if raw == nil {
			return nil
		}
		var rec sessionRec
		if json.Unmarshal(raw, &rec) != nil {
			return nil
		}
		exp, err := time.Parse(time.RFC3339, rec.Expires)
		if err != nil || time.Now().UTC().After(exp) {
			return nil
		}
		name, ok = rec.Username, true
		return nil
	})
	return name, ok
}

func PurgeSessions(st *store.Store) (int, error) {
	var n int
	err := st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("sessions"))
		now := time.Now().UTC()
		return b.ForEach(func(k, v []byte) error {
			expired := true
			var rec sessionRec
			if json.Unmarshal(v, &rec) == nil {
				if exp, err := time.Parse(time.RFC3339, rec.Expires); err == nil {
					expired = now.After(exp)
				}
			}
			if expired {
				n++
				return b.Delete(k)
			}
			return nil
		})
	})
	return n, err
}

func SessionUser(st *store.Store, token string) (string, bool) {
	name, ok := sessionLookup(st, token)
	if !ok {
		return "", false
	}
	var active bool
	_ = st.View(func(tx *bolt.Tx) error {
		u, found := GetStoredUser(tx, name)
		active = found && u.IsActive
		return nil
	})
	if !active {
		return "", false
	}
	return name, true
}

func DeleteSession(st *store.Store, token string) {
	_ = st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("sessions")).Delete([]byte(token))
	})
}

func DeleteUserSessions(tx *bolt.Tx, username string) error {
	b := tx.Bucket([]byte("sessions"))
	return b.ForEach(func(k, v []byte) error {
		var rec sessionRec
		if json.Unmarshal(v, &rec) != nil || rec.Username != username {
			return nil
		}
		return b.Delete(k)
	})
}

func DeleteUserShelves(tx *bolt.Tx, username string) error {
	b := tx.Bucket([]byte("shelves"))
	prefix := username + "\x00"
	return b.ForEach(func(k, v []byte) error {
		if !strings.HasPrefix(string(k), prefix) {
			return nil
		}
		return b.Delete(k)
	})
}

func AuthEnabled(st *store.Store) bool {
	v, ok := settingValue(st, "GOSOPDS_AUTH")
	if !ok || v == "" {
		return true
	}
	switch strings.ToLower(v) {
	case "0", "false", "no", "off":
		return false
	}
	return true
}

func settingValue(st *store.Store, key string) (string, bool) {
	var out string
	found := false
	_ = st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("settings"))
		if b == nil {
			return nil
		}
		v := b.Get([]byte(key))
		if v == nil {
			return nil
		}
		var rec store.Setting
		if json.Unmarshal(v, &rec) == nil {
			out = rec.Value
		} else {
			out = string(v)
		}
		found = true
		return nil
	})
	return out, found
}

func BasicAuthUser(st *store.Store, r *http.Request) (string, bool) {
	hdr := r.Header.Get("Authorization")
	if hdr == "" {
		return "", false
	}
	meth, data, found := strings.Cut(hdr, " ")
	if !found || !strings.EqualFold(meth, "basic") {
		return "", false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(data))
	if err != nil {
		return "", false
	}
	username, password, found := strings.Cut(string(raw), ":")
	if !found {
		return "", false
	}
	u, ok := Authenticate(st, username, password)
	if !ok {
		return "", false
	}
	return u.Username, true
}

func UserFromRequest(st *store.Store, r *http.Request) (string, bool) {
	if name, ok := BasicAuthUser(st, r); ok {
		return name, true
	}
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return "", false
	}
	return SessionUser(st, c.Value)
}

func shelfKey(username string, uid uint64) []byte {
	return []byte(username + "\x00" + string(store.UIDKey(uid)))
}

func AddToShelf(st *store.Store, username string, uid uint64) error {
	return st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("shelves"))
		k := shelfKey(username, uid)
		if b.Get(k) != nil {
			return nil
		}
		return b.Put(k, []byte(store.NowRFC3339()))
	})
}

func RemoveFromShelf(st *store.Store, username string, uid uint64) error {
	return st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("shelves")).Delete(shelfKey(username, uid))
	})
}

func ClearShelf(st *store.Store, username string) (int, error) {
	removed := 0
	err := st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("shelves"))
		prefix := []byte(username + "\x00")
		keys := make([][]byte, 0, 16)
		c := b.Cursor()
		for k, _ := c.Seek(prefix); k != nil && strings.HasPrefix(string(k), string(prefix)); k, _ = c.Next() {
			keys = append(keys, append([]byte{}, k...))
		}
		for _, k := range keys {
			if err := b.Delete(k); err != nil {
				return err
			}
			removed++
		}
		return nil
	})
	return removed, err
}

func ShelfGet(st *store.Store, username string, uid uint64) (ShelfEntry, bool) {
	var out ShelfEntry
	var ok bool
	_ = st.View(func(tx *bolt.Tx) error {
		v := tx.Bucket([]byte("shelves")).Get(shelfKey(username, uid))
		if v == nil {
			return nil
		}
		out = ShelfEntry{UID: uid, Readtime: string(v)}
		ok = true
		return nil
	})
	return out, ok
}

func ShelfList(st *store.Store, username string) []ShelfEntry {
	var out []ShelfEntry
	_ = st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("shelves"))
		prefix := []byte(username + "\x00")
		c := b.Cursor()
		for k, v := c.Seek(prefix); k != nil && strings.HasPrefix(string(k), string(prefix)); k, v = c.Next() {
			uid, err := strconv.ParseUint(string(k[len(prefix):]), 10, 64)
			if err != nil {
				continue
			}
			out = append(out, ShelfEntry{UID: uid, Readtime: string(v)})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Readtime != out[j].Readtime {
				return out[i].Readtime > out[j].Readtime
			}
			return out[i].UID < out[j].UID
		})
		return nil
	})
	return out
}
