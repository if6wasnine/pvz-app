// Package middleware обеспечивает сессии, актуальные роли и CSRF-защиту.
package middleware

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"net/http"
	"pvz-app/internal/models"
	"pvz-app/internal/repository"
	"strings"
	"sync"
	"time"
)

const cookieName = "pvz_session"
const lifetime = 12 * time.Hour

// Session хранится только на сервере. Cookie содержит случайный идентификатор.
type Session struct {
	ID      string
	CSRF    string
	UserID  int64
	Expires time.Time
}

// Sessions защищает карту от одновременного доступа обработчиков.
type Sessions struct {
	mu     sync.Mutex
	items  map[string]Session
	Secure bool
}

func NewSessions(secure bool) *Sessions {
	return &Sessions{items: make(map[string]Session), Secure: secure}
}
func randomToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
func (s *Sessions) get(id string) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.items[id]
	if ok && time.Now().After(session.Expires) {
		delete(s.items, id)
		ok = false
	}
	return session, ok
}
func (s *Sessions) remove(id string) { s.mu.Lock(); defer s.mu.Unlock(); delete(s.items, id) }
func (s *Sessions) create(c *gin.Context, userID int64) (Session, error) {
	id, err := randomToken()
	if err != nil {
		return Session{}, err
	}
	csrf, err := randomToken()
	if err != nil {
		return Session{}, err
	}
	session := Session{ID: id, CSRF: csrf, UserID: userID, Expires: time.Now().Add(lifetime)}
	s.mu.Lock()
	for key, item := range s.items {
		if time.Now().After(item.Expires) {
			delete(s.items, key)
		}
	}
	s.items[id] = session
	s.mu.Unlock()
	http.SetCookie(c.Writer, &http.Cookie{Name: cookieName, Value: id, Path: "/", MaxAge: int(lifetime.Seconds()), Expires: session.Expires, HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteLaxMode})
	c.Set("session", session)
	return session, nil
}

// Rotate меняет идентификатор и CSRF при входе, исключая фиксацию сессии.
func (s *Sessions) Rotate(c *gin.Context, userID int64) error {
	old := CurrentSession(c)
	if _, err := s.create(c, userID); err != nil {
		return err
	}
	s.remove(old.ID)
	return nil
}
func (s *Sessions) Logout(c *gin.Context) {
	s.remove(CurrentSession(c).ID)
	http.SetCookie(c.Writer, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteLaxMode})
}
func CurrentSession(c *gin.Context) Session {
	v, _ := c.Get("session")
	session, _ := v.(Session)
	return session
}
func CurrentUser(c *gin.Context) (models.User, bool) {
	v, ok := c.Get("user")
	user, valid := v.(models.User)
	return user, ok && valid
}

// Load перечитывает пользователя из БД на каждом запросе: смена роли действует сразу.
func (s *Sessions) Load(repo *repository.Repository) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, _ := c.Cookie(cookieName)
		session, ok := s.get(id)
		if !ok {
			var err error
			session, err = s.create(c, 0)
			if err != nil {
				c.AbortWithStatusJSON(500, gin.H{"error": "Не удалось создать сессию."})
				return
			}
		}
		c.Set("session", session)
		if session.UserID != 0 {
			user, err := repo.UserByID(session.UserID)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				s.Logout(c)
			} else if err != nil {
				c.AbortWithStatusJSON(500, gin.H{"error": "Не удалось проверить сессию. Попробуйте позже."})
				return
			} else {
				c.Set("user", user)
			}
		}
		c.Next()
	}
}

func RequireAuth(page bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := CurrentUser(c); !ok {
			if page {
				c.Redirect(http.StatusSeeOther, "/login")
				c.Abort()
			} else {
				c.AbortWithStatusJSON(401, gin.H{"error": "Требуется вход в систему."})
			}
			return
		}
		c.Next()
	}
}
func RequireAdmin(page bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := CurrentUser(c)
		if !ok {
			c.AbortWithStatusJSON(401, gin.H{"error": "Требуется вход в систему."})
			return
		}
		if user.Role != models.RoleAdmin {
			if page {
				c.HTML(403, "error.html", gin.H{"Title": "Доступ запрещён", "Code": 403, "Message": "Раздел доступен только администратору.", "Link": "/orders"})
				c.Abort()
			} else {
				c.AbortWithStatusJSON(403, gin.H{"error": "Недостаточно прав. Требуется роль администратора."})
			}
			return
		}
		c.Next()
	}
}

// CSRF проверяет все изменяющие запросы, включая вход, регистрацию и выход.
func CSRF() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead || c.Request.Method == http.MethodOptions {
			c.Next()
			return
		}
		token := c.GetHeader("X-CSRF-Token")
		expected := CurrentSession(c).CSRF
		if token == "" || expected == "" || subtle.ConstantTimeCompare([]byte(token), []byte(expected)) != 1 {
			c.AbortWithStatusJSON(403, gin.H{"error": "Неверный CSRF-токен. Обновите страницу и повторите действие."})
			return
		}
		c.Next()
	}
}

// SecurityHeaders запрещает встраивание страниц и выполнение внедрённого скрипта.
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "same-origin")
		c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		if !strings.HasPrefix(c.Request.URL.Path, "/static/") {
			c.Header("Cache-Control", "no-store")
		}
		c.Next()
	}
}
