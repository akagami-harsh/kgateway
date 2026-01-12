package discovery

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOAuthDiscoverer_GetJwksURI(t *testing.T) {
	tests := []struct {
		name            string
		oauthResponse   *OAuthServerMetadata
		oidcResponse    *OAuthServerMetadata
		oauthStatus     int
		oidcStatus      int
		expectedJwksURI string
		expectError     bool
	}{
		{
			name: "successful OAuth 2.0 discovery",
			oauthResponse: &OAuthServerMetadata{
				Issuer:  "https://example.com",
				JwksURI: "https://example.com/.well-known/jwks.json",
			},
			oauthStatus:     http.StatusOK,
			expectedJwksURI: "https://example.com/.well-known/jwks.json",
			expectError:     false,
		},
		{
			name:        "fallback to OpenID Connect discovery",
			oauthStatus: http.StatusNotFound,
			oidcResponse: &OAuthServerMetadata{
				Issuer:  "https://example.com",
				JwksURI: "https://example.com/openid/jwks",
			},
			oidcStatus:      http.StatusOK,
			expectedJwksURI: "https://example.com/openid/jwks",
			expectError:     false,
		},
		{
			name: "missing jwks_uri in response",
			oauthResponse: &OAuthServerMetadata{
				Issuer: "https://example.com",
				// JwksURI is empty
			},
			oauthStatus: http.StatusOK,
			expectError: true,
		},
		{
			name:        "both endpoints return 404",
			oauthStatus: http.StatusNotFound,
			oidcStatus:  http.StatusNotFound,
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")

				switch r.URL.Path {
				case wellKnownOAuthAuthorizationServerPath:
					if tt.oauthStatus != 0 {
						w.WriteHeader(tt.oauthStatus)
					}
					if tt.oauthResponse != nil && tt.oauthStatus == http.StatusOK {
						json.NewEncoder(w).Encode(tt.oauthResponse)
					}
				case wellKnownOpenIDConfigurationPath:
					if tt.oidcStatus != 0 {
						w.WriteHeader(tt.oidcStatus)
					}
					if tt.oidcResponse != nil && tt.oidcStatus == http.StatusOK {
						json.NewEncoder(w).Encode(tt.oidcResponse)
					}
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()

			discoverer := NewOAuthDiscoverer()
			jwksURI, err := discoverer.GetJwksURI(server.URL)

			if tt.expectError {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expectedJwksURI, jwksURI)
			}
		})
	}
}

func TestOAuthDiscoverer_GetMetadata(t *testing.T) {
	expectedMetadata := &OAuthServerMetadata{
		Issuer:  "https://kgateway.dev",
		JwksURI: "https://example.com/.well-known/jwks.json",
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == wellKnownOAuthAuthorizationServerPath {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(expectedMetadata)
		} else {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	discoverer := NewOAuthDiscoverer()
	metadata, err := discoverer.GetMetadata(server.URL)

	require.NoError(t, err)
	assert.Equal(t, expectedMetadata.Issuer, metadata.Issuer)
	assert.Equal(t, expectedMetadata.JwksURI, metadata.JwksURI)
}

func TestOAuthDiscoverer_Caching(t *testing.T) {
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(&OAuthServerMetadata{
			Issuer:  "https://example.com",
			JwksURI: "https://example.com/.well-known/jwks.json",
		})
	}))
	defer server.Close()

	discoverer := NewOAuthDiscoverer()

	// First call should hit the server
	_, err := discoverer.GetMetadata(server.URL)
	require.NoError(t, err)
	assert.Equal(t, 1, callCount)

	// Second call should use cache
	_, err = discoverer.GetMetadata(server.URL)
	require.NoError(t, err)
	assert.Equal(t, 1, callCount) // Should still be 1
}
