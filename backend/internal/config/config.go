package config

import (
	"os"
	"strings"
	"time"
)

// Config holds application configuration loaded from environment variables.
type Config struct {
	Port           string
	MongoURI       string
	MongoDatabase  string
	JWTSecret      string
	GinMode        string
	TokenTTL       time.Duration
	CookieName     string
	CookieDomain   string
	CookieSecure   bool
	CookieSameSite string
	SMTPHost       string
	SMTPPort       string
	SMTPUsername   string
	SMTPPassword   string
	SMTPFrom       string
	FrontendURL    string
	AdminEmails    []string
	// Cloudinary configuration
	CloudinaryURL       string // CLOUDINARY_URL format: cloudinary://api_key:api_secret@cloud_name
	CloudinaryCloudName string
	CloudinaryAPIKey    string
	CloudinaryAPISecret string
}

// Load reads configuration from environment variables and applies sane defaults.
func Load() *Config {
	cfg := &Config{
		Port:          getEnv("PORT", "8080"),
		MongoURI:      getEnv("MONGODB_URI", "mongodb://localhost:27017"),
		MongoDatabase: getEnv("MONGODB_DATABASE", "generative_art_marketplace"),
		JWTSecret:     getEnv("JWT_SECRET", "dev-secret"),
		GinMode:       getEnv("GIN_MODE", "debug"),
		CookieName:    getEnv("AUTH_TOKEN_NAME", "auth_token"),
		// 7 days expiry by default
		TokenTTL:       7 * 24 * time.Hour,
		CookieSecure:   getEnv("COOKIE_SECURE", "false") == "true",
		CookieDomain:   getEnv("COOKIE_DOMAIN", ""),
		CookieSameSite: getEnv("COOKIE_SAMESITE", "lax"),
		SMTPHost:       getEnv("SMTP_HOST", "localhost"),
		SMTPPort:       getEnv("SMTP_PORT", "1025"),
		SMTPUsername:   getEnv("SMTP_USERNAME", ""),
		SMTPPassword:   getEnv("SMTP_PASSWORD", ""),
		SMTPFrom:       getEnv("SMTP_FROM", "noreply@localhost"),
		FrontendURL:    getEnv("FRONTEND_URL", "http://localhost:5173"),
		AdminEmails:    splitEmails(os.Getenv("ADMIN_EMAILS")),
		// Cloudinary configuration
		CloudinaryURL:       getEnv("CLOUDINARY_URL", ""),
		CloudinaryCloudName: getEnv("CLOUDINARY_CLOUD_NAME", ""),
		CloudinaryAPIKey:    getEnv("CLOUDINARY_API_KEY", ""),
		CloudinaryAPISecret: getEnv("CLOUDINARY_API_SECRET", ""),
	}

	return cfg
}

func (c *Config) IsAdminEmail(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return false
	}
	for _, adminEmail := range c.AdminEmails {
		if email == adminEmail {
			return true
		}
	}
	return false
}

func splitEmails(value string) []string {
	var emails []string
	for _, email := range strings.Split(value, ",") {
		if email = strings.ToLower(strings.TrimSpace(email)); email != "" {
			emails = append(emails, email)
		}
	}
	return emails
}

func getEnv(key, fallback string) string {
	val := os.Getenv(key)
	if val == "" {
		return fallback
	}
	return val
}
