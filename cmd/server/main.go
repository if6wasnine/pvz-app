// Сервер информационно-справочной системы пункта выдачи заказов.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"pvz-app/internal/config"
	"pvz-app/internal/database"
	"pvz-app/internal/handlers"
	"pvz-app/internal/middleware"
	"pvz-app/internal/repository"
	"pvz-app/internal/services"
	"syscall"
	"time"
)

func main() {
	if err := config.LoadEnvFile(".env"); err != nil {
		log.Fatal(err)
	}
	if os.Getenv("DATABASE_URL") == "" {
		log.Fatal("не задан DATABASE_URL: создайте .env из .env.example в папке запуска или задайте переменную окружения")
	}
	db, err := database.Open(os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	if err = database.Migrate(db); err != nil {
		log.Fatal("Не удалось подготовить таблицы и ограничения PostgreSQL.")
	}
	if err = database.Seed(db); err != nil {
		log.Fatal("Не удалось подготовить начальные данные.")
	}
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	repo := &repository.Repository{DB: db}
	service := &services.Service{Repo: repo}
	router := handlers.Router(service, middleware.NewSessions(os.Getenv("COOKIE_SECURE") == "true"))
	server := &http.Server{Addr: addr, Handler: router, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			log.Print("Не удалось завершить все HTTP-запросы.")
		}
	}()
	log.Printf("Система ПВЗ запущена: http://%s", addr)
	if err = server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal("Не удалось запустить HTTP-сервер. Проверьте HTTP_ADDR и доступность порта.")
	}
}
