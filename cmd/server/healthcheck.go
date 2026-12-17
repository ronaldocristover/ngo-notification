package main

import (
	"fmt"
	"net/http"
	"time"
)

const healthcheckTimeout = 3 * time.Second

func probeHealth(port int) error {
	return probeHealthURL(fmt.Sprintf("http://127.0.0.1:%d/health", port))
}

func probeHealthURL(url string) error {
	client := &http.Client{Timeout: healthcheckTimeout}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return nil
}
