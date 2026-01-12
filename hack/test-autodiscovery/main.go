package main

import (
	"crypto/tls"
	"fmt"
	"net/http"

	"github.com/kgateway-dev/kgateway/v2/pkg/agentgateway/discovery"
)

func main() {
	issuer := "https://localhost:8443"

	fmt.Println("Testing JWKS URI Auto-Discovery")
	fmt.Println("================================")
	fmt.Printf("Issuer: %s\n\n", issuer)

	// Create a discoverer with TLS config that skips verification (for self-signed cert)
	discoverer := discovery.NewOAuthDiscovererWithTLS(&tls.Config{
		InsecureSkipVerify: true,
	})

	// Test discovery
	jwksURI, err := discoverer.GetJwksURI(issuer)
	if err != nil {
		fmt.Printf("❌ Error: %v\n", err)
		return
	}

	fmt.Printf("✅ Successfully discovered JWKS URI: %s\n\n", jwksURI)

	// Also get full metadata
	metadata, err := discoverer.GetMetadata(issuer)
	if err != nil {
		fmt.Printf("❌ Error getting metadata: %v\n", err)
		return
	}

	fmt.Println("OAuth 2.0 Server Metadata:")
	fmt.Println("--------------------------")
	fmt.Printf("  Issuer: %s\n", metadata.Issuer)
	fmt.Printf("  JWKS URI: %s\n", metadata.JwksURI)

	// Verify we can actually fetch the JWKS from the discovered URI
	fmt.Println("\nVerifying JWKS fetch from discovered URI...")
	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	resp, err := client.Get(jwksURI)
	if err != nil {
		fmt.Printf("❌ Error fetching JWKS: %v\n", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		fmt.Printf("✅ Successfully fetched JWKS from %s (status: %d)\n", jwksURI, resp.StatusCode)
	} else {
		fmt.Printf("❌ Unexpected status code: %d\n", resp.StatusCode)
	}
}
