package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/go-telegram/bot/models"

	docsbot "github.com/alexe0110/most-app/internal/docsbot/telegram"
	stickerbot "github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

func renderCommandsDoc(context.Context, string) (string, error) {
	var b strings.Builder
	b.WriteString("# Команды ботов\n\n")
	b.WriteString("Меню команд из `telegram.Commands()` каждого бота, в порядке меню.\n")
	fmt.Fprintf(&b, "\n## Most Files\n\nКоманды вне меню описаны в `docs/product.md`.\n\n%s", renderCommands(docsbot.Commands()))
	fmt.Fprintf(&b, "\n## Most Stickers\n\nКоманды вне меню описаны в `docs/stickerbot.md`.\n\n%s", renderCommands(stickerbot.Commands()))
	return b.String(), nil
}

func renderCommands(cmds []models.BotCommand) string {
	var b strings.Builder
	b.WriteString("| Команда | Описание |\n|---|---|\n")
	for _, c := range cmds {
		fmt.Fprintf(&b, "| `/%s` | %s |\n", c.Command, cell(c.Description))
	}
	return b.String()
}
