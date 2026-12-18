//go:build integration

package telegram_test

import (
	"os"
	"testing"

	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Run(m)) }
