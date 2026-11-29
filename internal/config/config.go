package config

import (
	"log/slog"

	"github.com/Robotech-Org/driver-management/internal/data/dm_svc_db"
	"github.com/cloudinary/cloudinary-go/v2"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Config struct {
	DB      *pgxpool.Pool
	Logger  *slog.Logger
	BaseURL string
	// FrontendURL is the website address used in password reset links.
	FrontendURL string
	ServerPort  string
	Queries     dm_svc_db.Queries
	SECRETKEY   string
	CLOUDINARY  *cloudinary.Cloudinary
}

func Load() (*Config, error) {
	return nil, nil
}
