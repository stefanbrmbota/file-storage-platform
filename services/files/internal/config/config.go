package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all settings for the Files service. Values come only from
// environment variables (US-31), never from hardcoded addresses or secrets.
type Config struct {
	Port            string
	MongoURI        string
	MongoDB         string
	MinioEndpoint   string
	MinioAccessKey  string
	MinioSecretKey  string
	MinioBucket     string
	MinioUseSSL     bool
	UsersServiceURL string
	InternalToken   string        // shared secret for internal calls (X-Internal-Token); never logged
	RequestTimeout  time.Duration // rok poziva Users servisa dok korisnik čeka (quota/reserve)
	// QuotaReleaseTimeout je rok za quota/release (US-49). Release je kompenzacija
	// posle neuspelog otpremanja ili posle smanjenja datoteke: korisnik je već
	// dobio odgovor, pa poziv sme da čeka duže, da kvota ne ostane zauzeta.
	QuotaReleaseTimeout time.Duration
	// SharingServiceURL je adresa Sharing servisa za spisak deljenja (S7, US-50);
	// prazno = sadržaj foldera se prikazuje bez spiska deljenja.
	SharingServiceURL string
	// SharingTimeout je rok poziva Sharing servisa. Kratak je, jer spisak
	// deljenja samo dopunjuje prikaz i ne sme da uspori sadržaj foldera.
	SharingTimeout time.Duration
	// NatsURL je adresa message brokera (US-46); prazno = događaji se ne šalju.
	NatsURL string
	// NatsToken je tajna za prijavu na broker; nikad se ne loguje.
	NatsToken      string
	MaxUploadBytes int64
	// AllowedExtensions je whitelist ekstenzija za otpremanje (US-65); prazno = svi poznati tipovi.
	AllowedExtensions []string
}

func Load() Config {
	return Config{
		Port:                getEnv("FILES_PORT", "8082"),
		MongoURI:            getEnv("FILES_MONGO_URI", "mongodb://localhost:27017"),
		MongoDB:             getEnv("FILES_MONGO_DB", "files"),
		MinioEndpoint:       getEnv("MINIO_ENDPOINT", "localhost:9000"),
		MinioAccessKey:      os.Getenv("MINIO_ACCESS_KEY"),
		MinioSecretKey:      os.Getenv("MINIO_SECRET_KEY"),
		MinioBucket:         getEnv("MINIO_BUCKET", "files"),
		MinioUseSSL:         os.Getenv("MINIO_USE_SSL") == "true",
		UsersServiceURL:     getEnv("USERS_SERVICE_URL", "http://localhost:8081"),
		InternalToken:       os.Getenv("INTERNAL_TOKEN"),
		RequestTimeout:      getDuration("FILES_REQUEST_TIMEOUT", 5*time.Second),
		QuotaReleaseTimeout: getDuration("FILES_QUOTA_RELEASE_TIMEOUT", 10*time.Second),
		SharingServiceURL:   os.Getenv("SHARING_SERVICE_URL"),
		SharingTimeout:      getDuration("FILES_SHARING_TIMEOUT", 2*time.Second),
		NatsURL:             os.Getenv("NATS_URL"),
		NatsToken:           os.Getenv("NATS_TOKEN"),
		MaxUploadBytes:      getInt64("FILES_MAX_UPLOAD_BYTES", 100<<20), // 100 MB
		AllowedExtensions:   strings.Split(os.Getenv("FILES_ALLOWED_EXTENSIONS"), ","),
	}
}

func getInt64(key string, fallback int64) int64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getDuration(key string, fallback time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return fallback
}
