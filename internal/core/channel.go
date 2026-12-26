package core

import "context"

type Config struct {
	Receipts  bool              `json:"receipts,omitempty"`
	Type      string            `json:"type"`
	Enabled   bool              `json:"enabled"`
	URL       string            `json:"url,omitempty"`
	SecretEnv string            `json:"secret_env,omitempty"`
	Legacy    bool              `json:"-"`
	Secret    string            `json:"secret,omitempty"`
	Fields    map[string]string `json:"fields,omitempty"`
}

type Delivery struct {
	Event    string       `json:"event"`
	Sequence int64        `json:"sequence"`
	Channel  string       `json:"channel"`
	Request  HumanRequest `json:"request"`
	Token    string       `json:"access_token,omitempty"`
}

type Inbound func(Reply) (HumanRequest, error)
type ChannelAdapter interface {
	Name() string
	Capabilities() []string
	ConfigSchema() map[string]string
	ValidateConfig(Config) error
	SendRequest(context.Context, Config, Delivery) error
	SendResolution(context.Context, Config, Delivery) error
	SendReminder(context.Context, Config, Delivery) error
	StartInbound(context.Context, Config, Inbound) error
}

type ChannelRegistry map[string]ChannelAdapter

func Registry(adapters ...ChannelAdapter) ChannelRegistry {
	r := ChannelRegistry{}
	for _, a := range adapters {
		r[a.Name()] = a
	}
	return r
}

// Checkpoint is provided only by a trusted inbound worker. Its cursor and
// response are committed together. Local paths stay off the delivery stream.
type Checkpoint struct {
	Scope, Event string
	Position     int64
	Paths        []string
}
