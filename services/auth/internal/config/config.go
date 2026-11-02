package config

import "os"

type Config struct {
	AppEnv         string
	DBHost         string
	DBPort         string
	DBUser         string
	DBPassword     string
	DBName         string
	GoogleClientID string
}

func Load() Config {
	return Config{
		AppEnv:         os.Getenv("APP_ENV"),
		DBHost:         os.Getenv("AUTH_DB_HOST"),
		DBPort:         os.Getenv("AUTH_DB_PORT"),
		DBUser:         os.Getenv("AUTH_DB_USER"),
		DBPassword:     os.Getenv("AUTH_DB_PASSWORD"),
		DBName:         os.Getenv("AUTH_DB_NAME"),
		GoogleClientID: os.Getenv("GOOGLE_CLIENT_ID"),
	}
}
