// Package handlers связывает маршруты Gin с сервисами приложения.
package handlers

import (
	"encoding/json"
	"errors"
	"github.com/gin-gonic/gin"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"pvz-app/internal/middleware"
	"pvz-app/internal/services"
	"pvz-app/web"
	"strconv"
	"strings"
)

// Handler содержит зависимости HTTP-слоя.
type Handler struct {
	Service  *services.Service
	Sessions *middleware.Sessions
}

// Router публикует страницы, статические файлы и REST API на одном Go-сервере.
func Router(service *services.Service, sessions *middleware.Sessions) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.CustomRecovery(func(c *gin.Context, _ any) {
		c.AbortWithStatusJSON(500, gin.H{"error": "Внутренняя ошибка сервера."})
	}), middleware.SecurityHeaders())
	_ = r.SetTrustedProxies(nil)
	r.SetHTMLTemplate(template.Must(template.ParseFS(web.Files, "*.html")))
	static, _ := fs.Sub(web.Files, "static")
	r.StaticFS("/static", http.FS(static))
	h := &Handler{service, sessions}
	r.Use(sessions.Load(service.Repo))
	r.GET("/", func(c *gin.Context) {
		if _, ok := middleware.CurrentUser(c); ok {
			c.Redirect(303, "/orders")
		} else {
			c.Redirect(303, "/login")
		}
	})
	for _, path := range []string{"/login", "/register"} {
		r.GET(path, h.authPage)
	}
	pages := r.Group("", middleware.RequireAuth(true))
	for _, path := range []string{"/orders", "/recipients", "/statistics", "/about"} {
		pages.GET(path, h.page)
	}
	pages.GET("/users", middleware.RequireAdmin(true), h.page)
	api := r.Group("/api")
	api.GET("/auth/session", h.session)
	auth := api.Group("/auth", middleware.CSRF())
	auth.POST("/register", h.register)
	auth.POST("/login", h.login)
	auth.POST("/logout", middleware.RequireAuth(false), h.logout)
	protected := api.Group("", middleware.RequireAuth(false), middleware.CSRF())
	protected.GET("/orders", h.orders)
	protected.POST("/orders", h.createOrder)
	protected.PUT("/orders/:id", h.updateOrder)
	protected.POST("/orders/:id/issue", h.issue)
	protected.GET("/recipients", h.recipients)
	protected.POST("/recipients", h.createRecipient)
	protected.PUT("/recipients/:id", h.updateRecipient)
	protected.GET("/statistics", h.statistics)
	admin := protected.Group("", middleware.RequireAdmin(false))
	admin.DELETE("/orders/:id", h.deleteOrder)
	admin.DELETE("/recipients/:id", h.deleteRecipient)
	admin.GET("/users", h.users)
	admin.PATCH("/users/:id/role", h.changeRole)
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.JSON(404, gin.H{"error": "Адрес API не найден."})
			return
		}
		c.HTML(404, "error.html", gin.H{"Title": "Страница не найдена", "Code": 404, "Message": "Проверьте адрес страницы.", "Link": "/orders"})
	})
	return r
}

func (h *Handler) authPage(c *gin.Context) {
	if _, ok := middleware.CurrentUser(c); ok {
		c.Redirect(303, "/orders")
		return
	}
	register := c.Request.URL.Path == "/register"
	title := "Вход в систему"
	if register {
		title = "Регистрация сотрудника"
	}
	c.HTML(200, "auth.html", gin.H{"Title": title, "Register": register})
}
func (h *Handler) page(c *gin.Context) {
	page := strings.TrimPrefix(c.Request.URL.Path, "/")
	titles := map[string]string{"orders": "Заказы", "recipients": "Получатели", "statistics": "Статистика", "users": "Пользователи", "about": "Об авторе"}
	user, _ := middleware.CurrentUser(c)
	c.HTML(200, "app.html", gin.H{"Title": titles[page], "Page": page, "User": user, "Admin": user.Role == "admin"})
}
func fail(c *gin.Context, err error) {
	var appError *services.Error
	if errors.As(err, &appError) {
		c.JSON(appError.Status, gin.H{"error": appError.Message})
		return
	}
	c.JSON(500, gin.H{"error": "Не удалось выполнить операцию. Попробуйте позже."})
}

// bind принимает один JSON-объект без неизвестных полей; размер ограничен 16 КиБ.
func bind(c *gin.Context, value any) bool {
	if c.ContentType() != "application/json" {
		fail(c, services.Invalid("Ожидается JSON с Content-Type: application/json."))
		return false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16*1024)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		fail(c, services.Invalid("Некорректный JSON или недопустимые поля запроса."))
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		fail(c, services.Invalid("Запрос должен содержать один JSON-объект."))
		return false
	}
	return true
}
func id(c *gin.Context) (int64, bool) {
	value, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || value <= 0 {
		fail(c, services.Invalid("Некорректный идентификатор записи."))
		return 0, false
	}
	return value, true
}
func (h *Handler) session(c *gin.Context) {
	user, ok := middleware.CurrentUser(c)
	var current any
	if ok {
		current = user
	}
	c.JSON(200, gin.H{"authenticated": ok, "user": current, "csrf_token": middleware.CurrentSession(c).CSRF})
}
func (h *Handler) register(c *gin.Context) {
	var input services.Credentials
	if !bind(c, &input) {
		return
	}
	user, err := h.Service.Register(input)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(201, gin.H{"message": "Регистрация завершена. Войдите в систему.", "user": user})
}
func (h *Handler) login(c *gin.Context) {
	var input services.Credentials
	if !bind(c, &input) {
		return
	}
	user, err := h.Service.Login(input)
	if err != nil {
		fail(c, err)
		return
	}
	if err = h.Sessions.Rotate(c, user.ID); err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"message": "Вход выполнен.", "user": user, "csrf_token": middleware.CurrentSession(c).CSRF})
}
func (h *Handler) logout(c *gin.Context) {
	h.Sessions.Logout(c)
	c.JSON(200, gin.H{"message": "Вы вышли из системы."})
}

// listQuery отклоняет ошибочную query-строку, которую стандартный Query иначе частично игнорирует.
func listQuery(c *gin.Context) (url.Values, bool) {
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		fail(c, services.Invalid("Некорректные параметры запроса."))
		return nil, false
	}
	for _, values := range values {
		if len(values) != 1 {
			fail(c, services.Invalid("Параметр запроса должен встречаться один раз."))
			return nil, false
		}
	}
	return values, true
}
func (h *Handler) orders(c *gin.Context) {
	query, ok := listQuery(c)
	if !ok {
		return
	}
	items, err := h.Service.Orders(query.Get("q"), query.Get("status"), query.Get("sort"), query.Get("direction"))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"data": items})
}
func (h *Handler) createOrder(c *gin.Context) {
	var input services.OrderInput
	if !bind(c, &input) {
		return
	}
	item, err := h.Service.CreateOrder(input)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(201, gin.H{"message": "Поступление заказа зарегистрировано.", "data": item})
}
func (h *Handler) updateOrder(c *gin.Context) {
	key, ok := id(c)
	if !ok {
		return
	}
	var input services.OrderInput
	if !bind(c, &input) {
		return
	}
	item, err := h.Service.UpdateOrder(key, input)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"message": "Заказ обновлён.", "data": item})
}
func (h *Handler) issue(c *gin.Context) {
	key, ok := id(c)
	if !ok {
		return
	}
	item, err := h.Service.Issue(key)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"message": "Заказ выдан.", "data": item})
}
func (h *Handler) deleteOrder(c *gin.Context) {
	key, ok := id(c)
	if !ok {
		return
	}
	if err := h.Service.DeleteOrder(key); err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"message": "Заказ удалён."})
}
func (h *Handler) recipients(c *gin.Context) {
	query, ok := listQuery(c)
	if !ok {
		return
	}
	items, err := h.Service.Recipients(query.Get("q"), query.Get("sort"), query.Get("direction"))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"data": items})
}
func (h *Handler) createRecipient(c *gin.Context) {
	var input services.RecipientInput
	if !bind(c, &input) {
		return
	}
	item, err := h.Service.CreateRecipient(input)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(201, gin.H{"message": "Получатель добавлен.", "data": item})
}
func (h *Handler) updateRecipient(c *gin.Context) {
	key, ok := id(c)
	if !ok {
		return
	}
	var input services.RecipientInput
	if !bind(c, &input) {
		return
	}
	item, err := h.Service.UpdateRecipient(key, input)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"message": "Получатель обновлён.", "data": item})
}
func (h *Handler) deleteRecipient(c *gin.Context) {
	key, ok := id(c)
	if !ok {
		return
	}
	if err := h.Service.DeleteRecipient(key); err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"message": "Получатель удалён."})
}
func (h *Handler) statistics(c *gin.Context) {
	stats, err := h.Service.Statistics()
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"data": stats})
}
func (h *Handler) users(c *gin.Context) {
	users, err := h.Service.Users()
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"data": users})
}
func (h *Handler) changeRole(c *gin.Context) {
	key, ok := id(c)
	if !ok {
		return
	}
	var input services.RoleInput
	if !bind(c, &input) {
		return
	}
	user, err := h.Service.ChangeRole(key, input.Role)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"message": "Роль пользователя изменена.", "data": user})
}
