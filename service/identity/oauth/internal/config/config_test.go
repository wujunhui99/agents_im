package config

import (
	"testing"

	"github.com/zeromicro/go-zero/core/conf"
)

func TestLoadShippedConfig(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://agents_im:agents_im@127.0.0.1:5432/agents_im")
	var c Config
	if err := conf.Load("../../etc/oauth.yaml", &c, conf.UseEnv()); err != nil {
		t.Fatalf("load config: %v", err)
	}
	c = c.Normalize()
	if err := c.Validate(); err != nil {
		t.Fatalf("validate config: %v", err)
	}
	if c.Port != 8089 || c.AccessTokenTTL != 3600 || c.RefreshTokenTTL != 2592000 {
		t.Fatalf("config = %+v", c)
	}
	if c.IssuerURL != "http://127.0.0.1:8089" || c.ResourceURL != "http://127.0.0.1:8090" {
		t.Fatalf("issuer/resource = %q/%q", c.IssuerURL, c.ResourceURL)
	}
	if c.WebBaseURL != "http://127.0.0.1:5173" {
		t.Fatalf("web base url = %q", c.WebBaseURL)
	}
	if c.TokenAuth.AccessSecret == "" || c.DataSource == "" {
		t.Fatalf("secret/datasource did not load: %+v", c)
	}
}

func TestNormalizeAndValidate(t *testing.T) {
	c := Config{}.Normalize()
	if c.Port != 8089 || c.AccessTokenTTL != 3600 || c.Host != "0.0.0.0" {
		t.Fatalf("defaults = %+v", c)
	}
	if c.WebBaseURL != "https://agtim.xyz" {
		t.Fatalf("default WebBaseURL = %q", c.WebBaseURL)
	}
	if err := c.Validate(); err == nil {
		t.Fatal("empty datasource must be rejected")
	}
	c.DataSource = "postgres://test"
	c.IssuerURL = "https://issuer.example/"
	c.ResourceURL = "https://mcp.example/"
	c.TokenAuth.AccessSecret = "secret"
	c = c.Normalize()
	if err := c.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if c.IssuerURL != "https://issuer.example" || c.ResourceURL != "https://mcp.example" {
		t.Fatalf("trailing slashes not trimmed: %+v", c)
	}
}
