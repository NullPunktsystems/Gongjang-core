package discordrpc

import (
	"net/url"
	"strings"
)

const (
	minTextRunes   = 2
	maxTextRunes   = 128
	maxButtons     = 2
	maxButtonLabel = 32
	maxButtonURL   = 512
)

// Activity describes a Discord Rich Presence activity payload.
type Activity struct {
	Details    string
	State      string
	Project    string
	Timestamps *Timestamps
	Assets     *Assets
	Buttons    []Button
}

// Timestamps sets elapsed or remaining time markers in Unix seconds.
type Timestamps struct {
	Start int64
	End   int64
}

// Assets specifies Rich Presence artwork keys and hover tooltips.
type Assets struct {
	LargeImage string
	LargeText  string
	SmallImage string
	SmallText  string
}

// Button defines an interactive Rich Presence link button (max 2, https:// only).
type Button struct {
	Label string
	URL   string
}

// normalizeActivity returns a deep-copied Activity clamped to Discord IPC v1 limits.
func normalizeActivity(act Activity) Activity {
	out := Activity{
		Details: clampDiscordText(act.Details),
		State:   clampDiscordText(act.State),
		Project: strings.TrimSpace(act.Project),
	}

	if act.Timestamps != nil && (act.Timestamps.Start > 0 || act.Timestamps.End > 0) {
		ts := *act.Timestamps
		if ts.Start < 0 {
			ts.Start = 0
		}
		if ts.End < 0 {
			ts.End = 0
		}
		out.Timestamps = &ts
	}

	if act.Assets != nil {
		assets := Assets{
			LargeImage: clampRunes(strings.TrimSpace(act.Assets.LargeImage), maxTextRunes),
			LargeText:  clampDiscordText(act.Assets.LargeText),
			SmallImage: clampRunes(strings.TrimSpace(act.Assets.SmallImage), maxTextRunes),
			SmallText:  clampDiscordText(act.Assets.SmallText),
		}
		hasAny := assets.LargeImage != "" || assets.LargeText != "" ||
			assets.SmallImage != "" || assets.SmallText != ""
		if hasAny {
			out.Assets = &assets
		}
	}

	if len(act.Buttons) > 0 {
		buttons := make([]Button, 0, min(len(act.Buttons), maxButtons))
		for _, b := range act.Buttons {
			if len(buttons) >= maxButtons {
				break
			}
			label := clampRunes(strings.TrimSpace(b.Label), maxButtonLabel)
			rawURL := strings.TrimSpace(b.URL)
			if label == "" || !isValidButtonURL(rawURL) {
				continue
			}
			buttons = append(buttons, Button{
				Label: label,
				URL:   rawURL,
			})
		}
		if len(buttons) > 0 {
			out.Buttons = buttons
		}
	}

	return out
}

func clampDiscordText(s string) string {
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) < minTextRunes {
		return s + " "
	}
	if len(runes) > maxTextRunes {
		return string(runes[:maxTextRunes])
	}
	return s
}

func clampRunes(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen])
}

func isValidButtonURL(raw string) bool {
	if raw == "" || len(raw) > maxButtonURL {
		return false
	}
	if !strings.HasPrefix(raw, "https://") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "https" && u.Host != ""
}

func activitiesEqual(a, b Activity) bool {
	if a.Details != b.Details || a.State != b.State || a.Project != b.Project {
		return false
	}
	if !timestampsEqual(a.Timestamps, b.Timestamps) {
		return false
	}
	if !assetsEqual(a.Assets, b.Assets) {
		return false
	}
	if len(a.Buttons) != len(b.Buttons) {
		return false
	}
	for i := range a.Buttons {
		if a.Buttons[i] != b.Buttons[i] {
			return false
		}
	}
	return true
}

func timestampsEqual(a, b *Timestamps) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func assetsEqual(a, b *Assets) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
