package main

import (
	"fmt"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const (
	grokBotAnnounceChannelID = "abcdefghijklmnopqrstuvwxyz"
	grokBotAnnounceName      = "grok-bot-announce"

	defaultExcludedChannels = "abcdefghijklmnopqrstuvwxyz, grok-bot-announce"
	kvChannelDisabledPrefix = "channel_disabled:"
	slashCommandTrigger     = "bohica-social"
)

// Configuration holds System Console settings for GB.mmsocial.
type Configuration struct {
	ExcludedChannels       *string `json:"ExcludedChannels"`
	BlockedDomains         *string `json:"BlockedDomains"`
	EnableFallbackPreviews *bool   `json:"EnableFallbackPreviews"`
	EnableNoembedFallback  *bool   `json:"EnableNoembedFallback"`
	EnableYouTubePreviews  *bool   `json:"EnableYouTubePreviews"`
	ConvertHEICToJPEG      *bool   `json:"ConvertHEICToJPEG"`
}

// EffectiveConfig is the normalized, resolved runtime configuration.
type EffectiveConfig struct {
	ExcludedChannels       map[string]bool
	BlockedDomains         []string
	EnableFallbackPreviews bool
	EnableNoembedFallback  bool
	EnableYouTubePreviews  bool
	ConvertHEICToJPEG      bool
}

func defaultEffectiveConfig() *EffectiveConfig {
	return &EffectiveConfig{
		ExcludedChannels: map[string]bool{
			grokBotAnnounceChannelID: true,
			grokBotAnnounceName:      true,
		},
		BlockedDomains:         nil,
		EnableFallbackPreviews: true,
		EnableNoembedFallback:  true,
		EnableYouTubePreviews:  false,
		ConvertHEICToJPEG:      true,
	}
}

func splitList(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ';'
	})
	var out []string
	for _, f := range fields {
		s := strings.TrimSpace(strings.ToLower(f))
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func resolveConfig(cfg *Configuration) *EffectiveConfig {
	eff := defaultEffectiveConfig()
	if cfg == nil {
		return eff
	}
	if cfg.ExcludedChannels != nil {
		eff.ExcludedChannels = map[string]bool{}
		for _, item := range splitList(*cfg.ExcludedChannels) {
			eff.ExcludedChannels[item] = true
		}
	}
	if cfg.BlockedDomains != nil {
		eff.BlockedDomains = nil
		for _, d := range splitList(*cfg.BlockedDomains) {
			d = strings.TrimPrefix(d, "http://")
			d = strings.TrimPrefix(d, "https://")
			d = strings.TrimPrefix(d, "*.")
			d = strings.Trim(d, "./ ")
			if i := strings.IndexByte(d, '/'); i >= 0 {
				d = d[:i]
			}
			if d != "" {
				eff.BlockedDomains = append(eff.BlockedDomains, d)
			}
		}
	}
	if cfg.EnableFallbackPreviews != nil {
		eff.EnableFallbackPreviews = *cfg.EnableFallbackPreviews
	}
	if cfg.EnableNoembedFallback != nil {
		eff.EnableNoembedFallback = *cfg.EnableNoembedFallback
	}
	if cfg.EnableYouTubePreviews != nil {
		eff.EnableYouTubePreviews = *cfg.EnableYouTubePreviews
	}
	if cfg.ConvertHEICToJPEG != nil {
		eff.ConvertHEICToJPEG = *cfg.ConvertHEICToJPEG
	}
	return eff
}

func (p *Plugin) OnConfigurationChange() error {
	var cfg Configuration
	if err := p.API.LoadPluginConfiguration(&cfg); err != nil {
		return fmt.Errorf("failed to load plugin configuration: %w", err)
	}
	eff := resolveConfig(&cfg)
	p.configMu.Lock()
	p.config = eff
	p.configMu.Unlock()
	return nil
}

func (p *Plugin) getConfig() *EffectiveConfig {
	p.configMu.RLock()
	cfg := p.config
	p.configMu.RUnlock()
	if cfg == nil {
		return defaultEffectiveConfig()
	}
	return cfg
}

func (ec *EffectiveConfig) isDomainBlocked(host string) bool {
	h := hostOf(host)
	if h == "" {
		return false
	}
	for _, b := range ec.BlockedDomains {
		if h == b || strings.HasSuffix(h, "."+b) {
			return true
		}
	}
	return false
}

func (p *Plugin) isChannelExcludedByConfig(channelID string, cfg *EffectiveConfig) bool {
	if cfg.ExcludedChannels[strings.ToLower(channelID)] {
		return true
	}
	if len(cfg.ExcludedChannels) == 0 || p.API == nil {
		return false
	}
	ch, err := p.API.GetChannel(channelID)
	if err != nil || ch == nil {
		return false
	}
	return cfg.ExcludedChannels[strings.ToLower(ch.Name)]
}

func (p *Plugin) isChannelDisabledByKV(channelID string) bool {
	if p.API == nil {
		return false
	}
	val, appErr := p.API.KVGet(kvChannelDisabledPrefix + channelID)
	if appErr != nil || len(val) == 0 {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(string(val)), "true")
}

func (p *Plugin) isChannelExcluded(channelID string, cfg *EffectiveConfig) bool {
	if p.isChannelExcludedByConfig(channelID, cfg) {
		return true
	}
	return p.isChannelDisabledByKV(channelID)
}

func (p *Plugin) registerSlashCommand() error {
	return p.API.RegisterCommand(&model.Command{
		Trigger:          slashCommandTrigger,
		AutoComplete:     true,
		AutoCompleteDesc: "Turn GB.mmsocial link previews off or on in this channel, or check status",
		AutoCompleteHint: "[off|on|status]",
		DisplayName:      "GB.mmsocial",
		Description:      "Manage GB.mmsocial link previews for the current channel",
	})
}

func (p *Plugin) ExecuteCommand(_ *plugin.Context, args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	fields := strings.Fields(strings.TrimSpace(args.Command))
	action := "status"
	if len(fields) > 1 {
		action = strings.ToLower(fields[1])
	}
	cfg := p.getConfig()
	chID := args.ChannelId
	key := kvChannelDisabledPrefix + chID

	ephemeral := func(msg string) (*model.CommandResponse, *model.AppError) {
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         msg,
		}, nil
	}

	switch action {
	case "off", "disable":
		if appErr := p.API.KVSet(key, []byte("true")); appErr != nil {
			return ephemeral("Failed to disable GB.mmsocial previews in this channel: " + appErr.Error())
		}
		return ephemeral("GB.mmsocial link previews are now **OFF** in this channel. Run `/bohica-social on` to re-enable them.")

	case "on", "enable":
		if appErr := p.API.KVDelete(key); appErr != nil {
			return ephemeral("Failed to enable GB.mmsocial previews in this channel: " + appErr.Error())
		}
		if p.isChannelExcludedByConfig(chID, cfg) {
			return ephemeral("Cleared the channel toggle, but this channel is still listed in System Console **Excluded Channels** (`GB.mmsocial` settings), so previews remain **OFF** here.")
		}
		return ephemeral("GB.mmsocial link previews are now **ON** in this channel.")

	case "status":
		byCfg := p.isChannelExcludedByConfig(chID, cfg)
		byKV := p.isChannelDisabledByKV(chID)
		switch {
		case byCfg && byKV:
			return ephemeral("GB.mmsocial link previews are **OFF** in this channel (excluded in System Console and disabled via `/bohica-social off`).")
		case byCfg:
			return ephemeral("GB.mmsocial link previews are **OFF** in this channel (excluded in System Console settings).")
		case byKV:
			return ephemeral("GB.mmsocial link previews are **OFF** in this channel (disabled via `/bohica-social off`). Run `/bohica-social on` to re-enable.")
		default:
			return ephemeral("GB.mmsocial link previews are **ON** in this channel. Run `/bohica-social off` to disable them here.")
		}

	default:
		return ephemeral("Usage: `/bohica-social [off|on|status]`")
	}
}
