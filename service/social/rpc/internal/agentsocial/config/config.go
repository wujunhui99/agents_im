// Package config configures the local social-rpc AgentSocial service (issue #738).
package config

type Config struct {
	DataSource string `json:",optional"`
}
