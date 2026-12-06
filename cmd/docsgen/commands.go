package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot/telegram"
)

func renderCommandsDoc(context.Context, string) (string, error) {
	return renderCommands(telegram.Commands()), nil
}

func renderCommands(cmds []models.BotCommand) string {
	var b strings.Builder
	b.WriteString("# Команды бота\n\n")
	b.WriteString("Меню команд из `telegram.Commands()`, в порядке меню. Команды вне меню описаны в `docs/product.md`.\n\n")
	b.WriteString("| Команда | Описание |\n|---|---|\n")
	for _, c := range cmds {
		fmt.Fprintf(&b, "| `/%s` | %s |\n", c.Command, cell(c.Description))
	}
	return b.String()
}
