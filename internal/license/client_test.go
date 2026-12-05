package license

import "testing"

func TestResolveBaseURLByBuildType(t *testing.T) {
	tests := []struct {
		name        string
		buildType   string
		environment string
		wantURL     string
		wantEnv     string
	}{
		{"default dev", "dev", "", devBackendAPIBaseURL, "dev"},
		{"dev uppercase", "DEV", "", devBackendAPIBaseURL, "dev"},
		{"beta dev", "dev", " beta ", betaBackendAPIBaseURL, "beta"},
		{"dev with unrelated environment", "dev", "production", devBackendAPIBaseURL, "dev"},
		{"production ignores beta", "production", "beta", prodBackendAPIBaseURL, "prod"},
		{"debug ignores beta", "debug", "beta", prodBackendAPIBaseURL, "prod"},
		{"empty build type", "", "", prodBackendAPIBaseURL, "prod"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ENV", tt.environment)
			client := NewClientByBuildType(tt.buildType)
			if client.BaseURL() != tt.wantURL || client.Environment() != tt.wantEnv {
				t.Fatalf("client target = %q (%s), want %q (%s)", client.BaseURL(), client.Environment(), tt.wantURL, tt.wantEnv)
			}
		})
	}
}
