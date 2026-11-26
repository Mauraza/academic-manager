package app

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	DatabaseURL string
	Secret      []byte
	Location    *time.Location
	Addr        string
	Secure      bool
}

func LoadConfig() (Config, error) {
	c := Config{DatabaseURL: os.Getenv("DATABASE_URL"), Secret: []byte(os.Getenv("APP_SECRET")), Addr: os.Getenv("HTTP_ADDR")}
	if c.DatabaseURL == "" {
		return c, fmt.Errorf("DATABASE_URL is required")
	}
	if len(c.Secret) < 32 {
		return c, fmt.Errorf("APP_SECRET must contain at least 32 bytes")
	}
	if c.Addr == "" {
		c.Addr = "127.0.0.1:8080"
	}
	zone := os.Getenv("UNIVERSITY_TIMEZONE")
	if zone == "" {
		zone = "UTC"
	}
	var err error
	c.Location, err = time.LoadLocation(zone)
	if err != nil {
		return c, fmt.Errorf("UNIVERSITY_TIMEZONE: %w", err)
	}
	if value := os.Getenv("SECURE_COOKIES"); value != "" {
		c.Secure, err = strconv.ParseBool(value)
		if err != nil {
			return c, fmt.Errorf("SECURE_COOKIES: %w", err)
		}
	}
	return c, nil
}
