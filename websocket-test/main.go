package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"

	marketdata "websocket-test/proto"
)

type AuthResponse struct {
	Status string `json:"status"`
	Data   struct {
		AuthorizedRedirectURI string `json:"authorized_redirect_uri"`
	} `json:"data"`
}

func main() {
	token := os.Getenv("UPSTOX_TOKEN")

	if token == "" {
		log.Fatal("UPSTOX_TOKEN environment variable is missing")
	}

	// Step 1: Get WebSocket authorization URL
	req, err := http.NewRequest(
		"GET",
		"https://api.upstox.com/v3/feed/market-data-feed/authorize",
		nil,
	)
	if err != nil {
		log.Fatal(err)
	}

	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: 15 * time.Second}

	resp, err := client.Do(req)
	if err != nil {
		log.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Fatalf("Authorization failed: HTTP %d", resp.StatusCode)
	}

	var auth AuthResponse

	if err := json.NewDecoder(resp.Body).Decode(&auth); err != nil {
		log.Fatal(err)
	}

	wsURL := auth.Data.AuthorizedRedirectURI

	if wsURL == "" {
		log.Fatal("WebSocket URL not received")
	}

	fmt.Println("Authorization successful!")

	// Step 2: Connect WebSocket
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		log.Fatal("WebSocket connection failed:", err)
	}
	defer conn.Close()

	fmt.Println("WebSocket connected!")

	// Step 3: Subscribe to multiple stocks
	subscription := map[string]interface{}{
		"guid":   "tradecore-test-001",
		"method": "sub",
		"data": map[string]interface{}{
			"mode": "ltpc",
			"instrumentKeys": []string{
				"NSE_EQ|INE002A01018", // Reliance
				"NSE_EQ|INE467B01029", // TCS
				"NSE_EQ|INE009A01021", // Infosys
				"NSE_EQ|INE040A01034", // HDFC Bank
			},
		},
	}

	payload, err := json.Marshal(subscription)
	if err != nil {
		log.Fatal(err)
	}

	if err := conn.WriteMessage(websocket.BinaryMessage, payload); err != nil {
		log.Fatal("Subscription failed:", err)
	}

	fmt.Println("Subscribed to Reliance!")
	fmt.Println("Waiting for market data...")

	// Step 4: Receive and decode Protobuf data
	for {
		messageType, message, err := conn.ReadMessage()
		if err != nil {
			log.Println("WebSocket read error:", err)
			break
		}

		if messageType != websocket.BinaryMessage {
			continue
		}

		var response marketdata.FeedResponse

		err = proto.Unmarshal(message, &response)
		if err != nil {
			log.Println("Protobuf decoding failed:", err)
			continue
		}

		for instrumentKey, feed := range response.GetFeeds() {

			ltpc := feed.GetLtpc()

			if ltpc == nil {
				continue
			}

			fmt.Println("------------------------------")
			fmt.Println("Instrument:", instrumentKey)
			fmt.Printf("LTP: ₹%.2f\n", ltpc.GetLtp())
			fmt.Printf("Close Price: ₹%.2f\n", ltpc.GetCp())
			fmt.Printf("Last Traded Quantity: %d\n", ltpc.GetLtq())

			if ltpc.GetLtt() > 0 {
				tradeTime := time.UnixMilli(ltpc.GetLtt())
				fmt.Println("Last Trade Time:", tradeTime)
			}
		}
	}
}
