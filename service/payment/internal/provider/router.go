package provider

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RouterConfigError means the configured provider or strategy is invalid.
type RouterConfigError struct{ Message string }

func (e *RouterConfigError) Error() string { return e.Message }

// ProviderUnavailableError means the selected provider has no usable
// credentials in this process.
type ProviderUnavailableError struct{ Message string }

func (e *ProviderUnavailableError) Error() string { return e.Message }

// RouterConfig is the resolved static selection for one checkout.
type RouterConfig struct {
	Provider Name
	Strategy string
	Source   string // configmap | env | default
}

// RouterInspection is a non-throwing view for /healthz.
type RouterInspection struct {
	Provider         string
	Strategy         string
	Source           string
	Available        bool
	Error            string
	AvailableNames   []string
	ProviderCurrency map[string]string
}

// Router selects exactly one MoR from configuration. No country/amount/A-B
// strategy is implemented: strategy is accepted only as "single". The
// provider/strategy files are read on every Resolve so a ConfigMap switch is
// effective on the next checkout without a restart.
type Router struct {
	providers       map[Name]Provider
	configDir       string
	envProvider     string
	defaultProvider Name
}

// NewRouter builds a static router. providers may omit unconfigured providers.
func NewRouter(providers map[Name]Provider, configDir, envProvider string, defaultProvider Name) *Router {
	if defaultProvider == "" {
		defaultProvider = NameWaffo
	}
	return &Router{
		providers:       providers,
		configDir:       strings.TrimSpace(configDir),
		envProvider:     strings.TrimSpace(envProvider),
		defaultProvider: defaultProvider,
	}
}

func readOptionalFile(path, label string) (string, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, &RouterConfigError{Message: fmt.Sprintf("Could not read payment router %s from %s: %v", label, path, err)}
	}
	return strings.TrimSpace(string(raw)), true, nil
}

func parseProvider(value, origin string) (Name, error) {
	normalized := Name(strings.ToLower(strings.TrimSpace(value)))
	if normalized.Valid() {
		return normalized, nil
	}
	return "", &RouterConfigError{Message: fmt.Sprintf("Unsupported payment provider %q from %s; expected \"creem\", \"waffo\" or \"alipay\"", value, origin)}
}

func parseStrategy(value, origin string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if normalized == "" || normalized == "single" {
		return "single", nil
	}
	return "", &RouterConfigError{Message: fmt.Sprintf("Unsupported payment router strategy %q from %s; only \"single\" is implemented", value, origin)}
}

// ReadConfig reads provider/strategy fresh from the ConfigMap files, then env,
// then the safe default (waffo).
func (r *Router) ReadConfig() (RouterConfig, error) {
	var providerRaw string
	var strategyRaw string
	source := "default"
	hasStrategy := false

	if r.configDir != "" {
		value, found, err := readOptionalFile(filepath.Join(r.configDir, "provider"), "provider")
		if err != nil {
			return RouterConfig{}, err
		}
		providerRaw = value
		if found {
			source = "configmap"
		}
		strategyValue, strategyFound, err := readOptionalFile(filepath.Join(r.configDir, "strategy"), "strategy")
		if err != nil {
			return RouterConfig{}, err
		}
		strategyRaw = strategyValue
		hasStrategy = strategyFound
	}
	if providerRaw == "" {
		if r.envProvider != "" {
			providerRaw = r.envProvider
			source = "env"
		}
	}
	if providerRaw == "" {
		providerRaw = string(r.defaultProvider)
		source = "default"
	}
	providerName, err := parseProvider(providerRaw, source)
	if err != nil {
		return RouterConfig{}, err
	}
	strategyOrigin := "default"
	if hasStrategy {
		strategyOrigin = "configmap"
	}
	strategy, err := parseStrategy(strategyRaw, strategyOrigin)
	if err != nil {
		return RouterConfig{}, err
	}
	return RouterConfig{Provider: providerName, Strategy: strategy, Source: source}, nil
}

// Resolve returns the provider for the next checkout; invalid config or a
// selected provider without credentials fails loudly (never silently falls
// back to another provider).
func (r *Router) Resolve() (Provider, RouterConfig, error) {
	config, err := r.ReadConfig()
	if err != nil {
		return nil, RouterConfig{}, err
	}
	p, ok := r.providers[config.Provider]
	if !ok {
		return nil, RouterConfig{}, &ProviderUnavailableError{Message: fmt.Sprintf(
			"Payment provider %q is selected by %s but is not configured in this process (missing credentials)", config.Provider, config.Source)}
	}
	return p, config, nil
}

// Inspect is the non-throwing health view; credentials are never exposed.
func (r *Router) Inspect() RouterInspection {
	inspection := RouterInspection{
		ProviderCurrency: map[string]string{},
		AvailableNames:   r.AvailableProviders(),
	}
	config, err := r.ReadConfig()
	if err != nil {
		inspection.Source = "invalid"
		inspection.Error = err.Error()
	} else {
		inspection.Provider = string(config.Provider)
		inspection.Strategy = config.Strategy
		inspection.Source = config.Source
		inspection.Available = r.providers[config.Provider] != nil
	}
	for name, p := range r.providers {
		inspection.ProviderCurrency[string(name)] = p.Currency()
	}
	return inspection
}

// Provider returns a provider by name when it is configured in this process,
// independent of the active router selection. Webhook endpoints use this so a
// provider switch never drops checkouts started by the previous provider.
func (r *Router) Provider(name Name) (Provider, bool) {
	p, ok := r.providers[name]
	return p, ok
}

// AvailableProviders lists configured provider names in a stable order.
func (r *Router) AvailableProviders() []string {
	names := make([]string, 0, len(r.providers))
	for name := range r.providers {
		names = append(names, string(name))
	}
	sort.Strings(names)
	return names
}
