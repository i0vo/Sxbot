package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	OwnerID int64
	Token   string
	GroupID int64
	TGAPI   string
	ProxyOn bool
	Proxy   string
	DBHost  string
	DBType  string
	DBFile  string
	DBPort  int
	DBUser  string
	DBPass  string
	DBName  string
	DBSSL   string
	DBMax   int32
}

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("read .env: %w", err)
	}

	ownerID, err := int64Env("OWNER_ID")
	if err != nil {
		return Config{}, err
	}
	groupID, err := int64Env("GROUP_ID")
	if err != nil {
		return Config{}, err
	}
	dbType := strings.ToLower(env("DB_TYPE", "postgres"))
	if dbType != "postgres" && dbType != "sqlite" {
		return Config{}, errors.New("DB_TYPE must be postgres or sqlite")
	}
	dbMax, dbPort := 10, 5432
	if dbType == "postgres" {
		dbMax, err = intEnv("DB_MAX", 10)
		if err != nil {
			return Config{}, err
		}
		dbPort, err = intEnv("DB_PORT", 5432)
		if err != nil {
			return Config{}, err
		}
	}
	proxyOn, err := boolEnv("TG_PROXY_ENABLED", false)
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		DBType:  dbType,
		DBFile:  env("DB_FILE", "data/sxbot.db"),
		OwnerID: ownerID,
		Token:   strings.TrimSpace(os.Getenv("BOT_TOKEN")),
		GroupID: groupID,
		TGAPI:   env("TG_API", "https://api.telegram.org"),
		ProxyOn: proxyOn,
		Proxy:   strings.TrimSpace(os.Getenv("TG_PROXY_URL")),
		DBHost:  env("DB_HOST", "127.0.0.1"),
		DBPort:  dbPort,
		DBUser:  env("DB_USER", "postgres"),
		DBPass:  os.Getenv("DB_PASS"),
		DBName:  env("DB_NAME", "pao"),
		DBSSL:   env("DB_SSL", "disable"),
		DBMax:   int32(dbMax),
	}

	if cfg.Token == "" {
		return Config{}, errors.New("BOT_TOKEN is required")
	}
	if cfg.DBType == "postgres" && (cfg.DBPort < 1 || cfg.DBPort > 65535) {
		return Config{}, errors.New("DB_PORT must be between 1 and 65535")
	}
	if cfg.DBMax < 1 {
		return Config{}, errors.New("DB_MAX must be greater than zero")
	}
	if cfg.ProxyOn && cfg.Proxy == "" {
		return Config{}, errors.New("TG_PROXY_URL is required when TG_PROXY_ENABLED is true")
	}
	api, err := url.Parse(cfg.TGAPI)
	if err != nil || api.Scheme == "" || api.Host == "" {
		return Config{}, errors.New("TG_API must be an absolute URL")
	}
	host := strings.ToLower(strings.TrimSuffix(api.Hostname(), "."))
	local := host == "127.0.0.1" || host == "localhost" || host == "::1"
	trusted := host == "api.telegram.org" || local
	if !trusted {
		return Config{}, fmt.Errorf("TG_API host %q is not trusted; use api.telegram.org or localhost", api.Hostname())
	}
	if api.Scheme != "https" && !(api.Scheme == "http" && local) {
		return Config{}, errors.New("TG_API must use HTTPS, or HTTP on localhost")
	}
	return cfg, nil
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func int64Env(key string) (int64, error) {
	value := strings.TrimSpace(os.Getenv(key))
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	return n, nil
}

func intEnv(key string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	return n, nil
}

func boolEnv(key string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	enabled, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", key, err)
	}
	return enabled, nil
}
