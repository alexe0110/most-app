package main

// bot is what the reference docs need to know about one bot of the series.
type bot struct {
	Title       string // product name
	Cmd         string // directory of the binary
	ProductDoc  string // product doc, relative to docs/
	TelegramDir string // directory of the package with func Commands()
	Env         envSpec
}

// bots lists the bots of the series in the order of the docs. Every reference
// iterates it, so a new bot is one new entry here.
func bots() []bot {
	return []bot{
		{
			Title:       "Most Files",
			Cmd:         "cmd/docsbot",
			ProductDoc:  "products/most-files.md",
			TelegramDir: "internal/docsbot/telegram",
			Env:         envSpec{Load: "Load", Type: "Config", Validators: []string{"Config", "common", "telegram", "Migration"}},
		},
		{
			Title:       "Most Stickers",
			Cmd:         "cmd/stickerbot",
			ProductDoc:  "products/most-stickers.md",
			TelegramDir: "internal/stickerbot/telegram",
			Env:         envSpec{Load: "LoadStickers", Type: "Stickers", Validators: []string{"Stickers", "common", "telegram", "Migration"}},
		},
		{
			Title:       "Most Tools",
			Cmd:         "cmd/toolsbot",
			ProductDoc:  "products/most-tools.md",
			TelegramDir: "internal/toolsbot/telegram",
			Env:         envSpec{Load: "LoadTools", Type: "Tools", Validators: []string{"Tools", "telegram"}},
		},
	}
}
