package main

import (
	"log"

	"github.com/joho/godotenv"
)

func main() {
	if err := godotenv.Load(".env.trading"); err != nil {
		log.Println(".env.trading file not found; using environment variables")
	}

	log.Println("Starting TradeCore Trading Service...")
}
