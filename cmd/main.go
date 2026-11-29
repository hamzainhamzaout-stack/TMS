package main

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"os"

	"github.com/Robotech-Org/driver-management/internal/auth"
	"github.com/Robotech-Org/driver-management/internal/config"
	"github.com/Robotech-Org/driver-management/internal/data/dm_svc_db"
	"github.com/Robotech-Org/driver-management/internal/data/seed"
	"github.com/Robotech-Org/driver-management/internal/transport"
	"github.com/Robotech-Org/driver-management/internal/wiring"
	"github.com/Robotech-Org/driver-management/utils/mailer"
	"github.com/cloudinary/cloudinary-go/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

func main() {
	basectx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	godotenv.Load()

	baseURL := os.Getenv("DM_BASE_URL")
	if baseURL == "" {
		panic("DM_BASE_URL not set")
	}

	dbDsn := os.Getenv("DM_DB_DSN")
	if dbDsn == "" {
		panic("DM_DB_DSN not set")
	}

	serverPort := os.Getenv("PORT")
	if serverPort == "" {
		serverPort = os.Getenv("DM_SERVER_PORT")
	}
	if serverPort == "" {
		serverPort = "8091"
	}

	secretKey := os.Getenv("SECRET_KEY")
	if secretKey == "" {
		panic("SECRET_KEY not set")
	}

	cloudName := os.Getenv("CLOUDINARY_CLOUD_NAME")
	if cloudName == "" {
		panic("CLOUDINARY_CLOUD_NAME not set")
	}
	apiKey := os.Getenv("CLOUDINARY_API_KEY")
	if apiKey == "" {
		panic("CLOUDINARY_API_KEY not set")
	}
	apiSecret := os.Getenv("CLOUDINARY_API_SECRET")
	if apiSecret == "" {
		panic("CLOUDINARY_API_SECRET not set")
	}

	cld, err := cloudinary.NewFromParams(cloudName, apiKey, apiSecret)
	if err != nil {
		panic("Cloudinary initialization failed")
	}

	pool, err := pgxpool.New(basectx, dbDsn)
	if err != nil {
		panic("DB connection failed, err:" + err.Error())
	}
	defer pool.Close()

	if err := pool.Ping(basectx); err != nil {
		panic("DB ping failed")
	}

	queries := dm_svc_db.New(pool)

	config := config.Config{
		DB:          pool,
		Logger:      logger,
		BaseURL:     baseURL,
		FrontendURL: os.Getenv("FRONTEND_URL"),
		ServerPort:  serverPort,
		Queries:     *queries,
		SECRETKEY:   secretKey,
		CLOUDINARY:  cld,
	}

	di := wiring.NewDependencyContainer(config)

	if err := seed.RunAll(basectx, config); err != nil {
		log.Printf("Error %v", err)
	}

	setupAdminEmail(basectx, config)

	routes := transport.NewRoutes(di)

	log.Printf("Server starting on port %s", config.ServerPort)
	svc := http.Server{
		Addr:    ":" + config.ServerPort,
		Handler: routes,
	}

	if err := svc.ListenAndServe(); err != nil {
		log.Panicf("error starting server: %v", err)
	}

}

// setupAdminEmail saves ADMIN_EMAIL as the admin's email and warns when "forgot
// password" can't work. It isn't in seed.RunAll because RunAll stops
// early once an admin exists. Problems are logged and never stop the server.
func setupAdminEmail(ctx context.Context, cfg config.Config) {
	if err := auth.CheckFrontendURL(cfg.FrontendURL); err != nil {
		log.Printf("WARNING: forgot password will not work: %v", err)
	}
	if !mailer.Configured() {
		log.Printf("WARNING: forgot password will not work: %v", mailer.ErrNotConfigured)
	}

	raw := os.Getenv("ADMIN_EMAIL")
	if raw == "" {
		return
	}
	email, err := auth.NormalizeEmail(raw)
	if err != nil {
		log.Printf("WARNING: ADMIN_EMAIL ignored: %v", err)
		return
	}
	saved, err := cfg.Queries.SetFirstAdminEmail(ctx, email)
	switch {
	case err != nil:
		log.Printf("WARNING: could not save ADMIN_EMAIL: %v", err)
	case saved == 0:
		log.Print("ADMIN_EMAIL not used: the admin already has an email, or there isn't exactly one active admin")
	default:
		log.Print("Admin email saved from ADMIN_EMAIL")
	}
}
