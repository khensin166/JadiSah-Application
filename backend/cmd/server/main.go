package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"

	apigen "github.com/khensin166/JadiSah-Application/backend/generated/api"
	"github.com/khensin166/JadiSah-Application/backend/internal/api"
	"github.com/khensin166/JadiSah-Application/backend/internal/auth"
	"github.com/khensin166/JadiSah-Application/backend/internal/db"
	"github.com/khensin166/JadiSah-Application/backend/internal/logger"
	"github.com/khensin166/JadiSah-Application/backend/internal/models"
	"github.com/khensin166/JadiSah-Application/backend/internal/telemetry"
)

func main() {
	// 1. Multi-path .env load (mendukung eksekusi dari root, backend/, atau backend/cmd/server/)
	_ = godotenv.Load(".env", "../.env", "../../.env")

	// 2. Inisialisasi Structured JSON Logger
	log := logger.Init()
	log.Info("Starting JadiSah backend service initialization...")

	// 3. Initialize database, schema migration & seeding (sebelum tracer aktif agar DDL startup tidak memenuhi Tempo)
	database, err := db.Init()
	if err != nil {
		log.Error("Failed to initialize database connection", "error", map[string]any{
			"type":  "DatabaseConnectionError",
			"stack": err.Error(),
		})
		os.Exit(1)
	}
	log.Info("Database connection established successfully")

	if err := models.Migrate(database); err != nil {
		log.Error("Failed to migrate database schema", "error", map[string]any{
			"type":  "DatabaseMigrationError",
			"stack": err.Error(),
		})
		os.Exit(1)
	}
	log.Info("Database schema migration completed")

	if err := db.SeedRolesAndPermissions(database); err != nil {
		log.Error("Failed to seed database roles and permissions", "error", map[string]any{
			"type":  "DatabaseSeederError",
			"stack": err.Error(),
		})
		os.Exit(1)
	}

	// 4. Inisialisasi OpenTelemetry Tracer & aktifkan GORM SQL tracing untuk request runtime
	shutdownTracer, serviceName, err := telemetry.InitTracer(context.Background())
	if err != nil {
		log.Warn("Failed to initialize OpenTelemetry tracer, continuing without tracing", "error", err.Error())
	} else {
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = shutdownTracer(ctx)
		}()
	}
	if err := db.EnableTracing(database); err != nil {
		log.Warn("Failed to enable GORM OpenTelemetry tracing", "error", err.Error())
	}

	secret := os.Getenv("LIMEN_SECRET")
	if secret == "" {
		secret = "12345678901234567890123456789012" // 32 byte secret for dev
	}

	// 5. Initialize Limen
	limenInstance, err := auth.InitLimen(database, []byte(secret))
	if err != nil {
		log.Error("Failed to initialize Limen authentication", "error", map[string]any{
			"type":  "AuthInitError",
			"stack": err.Error(),
		})
		os.Exit(1)
	}

	// 6. Router Setup with Structured JSON Logger & Panic Recovery
	gin.SetMode(gin.ReleaseMode)
	if os.Getenv("GIN_MODE") == "debug" {
		gin.SetMode(gin.DebugMode)
	}

	r := gin.New()
	r.Use(otelgin.Middleware(serviceName, otelgin.WithFilter(func(req *http.Request) bool {
		switch req.URL.Path {
		case "/metrics", "/api/ping", "/readyz":
			return false
		default:
			return true
		}
	})))
	r.Use(telemetry.PrometheusMiddleware())
	r.Use(logger.Middleware())
	r.Use(logger.Recovery())

	// System endpoints: Prometheus metrics & Kubernetes readiness probe (liveness/startup pakai /api/ping yang sudah ada)
	r.GET("/metrics", gin.WrapH(promhttp.Handler()))
	r.GET("/readyz", func(c *gin.Context) {
		sqlDB, dbErr := database.DB()
		if dbErr != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if pingErr := sqlDB.PingContext(ctx); pingErr != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	})

	// CORS Setup (jika ALLOWED_ORIGINS diset di env, hanya izinkan origin tersebut)
	allowedOrigins := make(map[string]struct{})
	for _, o := range strings.Split(os.Getenv("ALLOWED_ORIGINS"), ",") {
		if trimmed := strings.TrimSpace(o); trimmed != "" {
			allowedOrigins[trimmed] = struct{}{}
		}
	}
	r.Use(cors.New(cors.Config{
		AllowOriginFunc: func(origin string) bool {
			if len(allowedOrigins) == 0 {
				return true
			}
			_, ok := allowedOrigins[origin]
			return ok
		},
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Length", "Content-Type", "Authorization", "Accept", "X-Request-ID"},
		ExposeHeaders:    []string{"Set-Cookie", "Set-Auth-Token", "X-Request-ID"},
		AllowCredentials: true,
	}))

	// Wrap limen http handler for gin
	limenHandler := limenInstance.Handler()
	r.Any("/api/auth/*any", gin.WrapH(limenHandler))

	// Initialize API Server
	apiServer := api.NewServer(limenInstance, database)

	// Register generated handlers
	apigen.RegisterHandlersWithOptions(r, apiServer, apigen.GinServerOptions{
		BaseURL: "",
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	srv := &http.Server{
		Addr:    ":" + port,
		Handler: r,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	go func() {
		log.Info("Starting HTTP server", "port", port, "address", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("Failed to start HTTP server", "error", map[string]any{
				"type":  "ServerStartError",
				"stack": err.Error(),
			})
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	log.Info("Shutting down HTTP server gracefully...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("HTTP server forced to shutdown", "error", err.Error())
	}
}
