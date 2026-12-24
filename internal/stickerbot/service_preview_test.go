package stickerbot_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestPreviewSticker(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	tests := []struct {
		name  string
		conv  stickerbottest.FakeConverter
		style stickerbot.Style
		want  stickerbot.Preview
		err   error
	}{
		{name: "opaque", want: stickerbot.Preview{PNG: []byte("white:png:photo")}},
		{
			name: "transparent", conv: stickerbottest.FakeConverter{Transparent: true},
			want: stickerbot.Preview{PNG: []byte("white:png:photo"), Transparent: true},
		},
		{
			name: "cut out, with an outline", conv: stickerbottest.FakeConverter{Transparent: true, CutOut: true},
			style: stickerbot.Style{Outline: stickerbot.OutlineThick},
			want:  stickerbot.Preview{PNG: []byte("tinted:png:photo+thick"), Transparent: true, CutOut: true},
		},
		{
			name: "with a text", style: stickerbot.Style{Text: "Мяу"},
			want: stickerbot.Preview{PNG: []byte("white:png:photo+«Мяу»")},
		},
		{
			name: "cut out, with a text on a plate", conv: stickerbottest.FakeConverter{Transparent: true, CutOut: true},
			style: stickerbot.Style{Text: "Мяу", Lettering: stickerbot.LetteringPlate},
			want:  stickerbot.Preview{PNG: []byte("tinted:png:photo+«Мяу»+plate"), Transparent: true, CutOut: true},
		},
		{name: "unreadable", conv: stickerbottest.FakeConverter{Err: boom}, err: boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(tt.conv)
			for range 2 { // the slot is given back
				got, err := e.svc.PreviewSticker(t.Context(), alice, stickerbot.Picture{FileID: "photo", Style: tt.style})
				require.ErrorIs(t, err, tt.err)
				require.Equal(t, tt.want, got)
			}
			require.Empty(t, e.sets.Calls())
			require.Empty(t, e.repo.Live(alice.ID))
		})
	}
}

func TestPreviewStickerSharesTheMediaBudgetNotThePackLock(t *testing.T) {
	t.Parallel()
	conv := stickerbottest.FakeConverter{W: 800, H: 600, Script: &stickerbottest.Script{}}
	e := newEnv(conv)
	e.addStickers(t, 1)
	pack := e.repo.Live(alice.ID)[0]
	errs := make(chan error, 1)

	deleting := e.sets.Block("DeleteSet")
	go func() {
		_, err := e.svc.DeletePack(context.Background(), alice, pack.ID)
		errs <- err
	}()
	deleting.RequireEntered(t)
	_, err := e.svc.PreviewSticker(t.Context(), alice, pic("photo"))
	require.NoError(t, err, "a change of a pack does not hold a preview")
	deleting.Release()
	require.NoError(t, stickerbottest.RequireReturn(t, errs))

	rendering := conv.Script.Block("Sticker")
	go func() {
		_, err := e.svc.PreviewSticker(context.Background(), alice, pic("photo"))
		errs <- err
	}()
	rendering.RequireEntered(t)
	_, err = e.svc.PreviewSticker(t.Context(), alice, pic("another"))
	require.ErrorIs(t, err, admission.ErrUserBusy)
	rendering.Release()
	require.NoError(t, stickerbottest.RequireReturn(t, errs))
}
