package config

import (
	"os"
	"strconv"
	"time"
)

const ServiceVersion = "0.4.2"

type Config struct {
	HTTPAddr          string
	HTTPReadTimeout   time.Duration
	RedisAddr         string
	RedisDB           int
	RedisPoolIdleTime time.Duration
	AerospikeHost     string
	AerospikePort     int
	AerospikeNS       string
	QuoteCacheTTL     time.Duration
}

func FromEnv() Config {
	return Config{
		HTTPAddr:          envString("HTTP_ADDR", ":8080"),
		HTTPReadTimeout:   envDuration("HTTP_READ_TIMEOUT", 15*time.Second),
		RedisAddr:         envString("REDIS_ADDR", "127.0.0.1:6379"),
		RedisDB:           envInt("REDIS_DB", 0),
		RedisPoolIdleTime: envDuration("REDIS_POOL_IDLE", 120*time.Second),
		AerospikeHost:     envString("AEROSPIKE_HOST", "127.0.0.1"),
		AerospikePort:     envInt("AEROSPIKE_PORT", 3000),
		AerospikeNS:       envString("AEROSPIKE_NAMESPACE", "test"),
		QuoteCacheTTL:     envDuration("QUOTE_CACHE_TTL", 5*time.Minute),
	}
}

func envString(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func envDuration(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}
