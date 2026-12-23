package config

import (
	"fmt"
	"os"
	"strconv"
)

type Config struct {
	Listen              string
	MetricsListen       string
	DataDir             string
	ViewHost            string
	AdminHost           string
	EmailDomain         string
	OrgName             string // optional, shown in page titles: "<OrgName> Arch Shelf"
	CSRFKeyFile         string
	OSSEndpoint         string
	OSSRegion           string
	OSSBucket           string
	OSSPrefix           string
	Backend             string
	FSBackupDir         string
	MaxBodyBytes        int64
	MaxConcurrentWrites int
	Role                string // "view" or "writer"
	ReconcileSchedule   string // "HH:MM" local time, default "03:00"
	InternalListen      string // loopback for /internal/reconcile
}

func Load() (*Config, error) {
	c := &Config{
		Listen:              getEnv("SHELF_LISTEN", ":8080"),
		MetricsListen:       getEnv("SHELF_METRICS_LISTEN", ":9090"),
		DataDir:             getEnv("SHELF_DATA_DIR", "/data"),
		ViewHost:            getEnv("SHELF_VIEW_HOST", "shelf.example.com"),
		AdminHost:           getEnv("SHELF_ADMIN_HOST", "shelf-admin.example.com"),
		EmailDomain:         getEnv("SHELF_EMAIL_DOMAIN", ""),
		OrgName:             getEnv("SHELF_ORG_NAME", ""),
		CSRFKeyFile:         getEnv("SHELF_CSRF_KEY_FILE", "/etc/arch-shelf/csrf/key"),
		OSSEndpoint:         getEnv("SHELF_OSS_ENDPOINT", "oss-cn-beijing-internal.aliyuncs.com"),
		OSSRegion:           getEnv("SHELF_OSS_REGION", "cn-beijing"),
		OSSBucket:           getEnv("SHELF_OSS_BUCKET", ""),
		OSSPrefix:           getEnv("SHELF_OSS_PREFIX", "pages/"),
		Backend:             getEnv("SHELF_BACKEND", "oss"),
		FSBackupDir:         getEnv("SHELF_FS_BACKUP_DIR", ""),
		MaxBodyBytes:        20971520,
		MaxConcurrentWrites: 8,
		Role:                getEnv("SHELF_ROLE", ""),
		ReconcileSchedule:   getEnv("SHELF_RECONCILE_SCHEDULE", "03:00"),
		InternalListen:      getEnv("SHELF_INTERNAL_LISTEN", "127.0.0.1:8081"),
	}

	if s := os.Getenv("SHELF_MAX_BODY_BYTES"); s != "" {
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("SHELF_MAX_BODY_BYTES: %w", err)
		}
		c.MaxBodyBytes = v
	}
	if s := os.Getenv("SHELF_MAX_CONCURRENT_WRITES"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil {
			return nil, fmt.Errorf("SHELF_MAX_CONCURRENT_WRITES: %w", err)
		}
		c.MaxConcurrentWrites = v
	}
	return c, nil
}

func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// SiteName is the name shown in page titles and headers: "Arch Shelf", or
// "<OrgName> Arch Shelf" when SHELF_ORG_NAME is set.
func (c *Config) SiteName() string {
	if c.OrgName == "" {
		return "Arch Shelf"
	}
	return c.OrgName + " Arch Shelf"
}
