package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Repo implements stickerbot.Repo.
type Repo struct {
	pool *pgxpool.Pool
	q    *Queries
}

var _ stickerbot.Repo = (*Repo)(nil)

// NewRepo wires Repo around an existing pool.
func NewRepo(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool, q: New(pool)} }

// Ready pings the database.
func (r *Repo) Ready(ctx context.Context) error {
	if err := r.pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}

func toPack(p StickersPack) stickerbot.Pack {
	return stickerbot.Pack{
		ID: stickerbot.PackID(p.ID.String()), User: stickerbot.UserID(p.UserID.String()),
		Kind: stickerbot.Kind(p.Kind), Name: p.Name, Title: p.Title, Count: int(p.Count),
		Grid:    stickerbot.Grid{Cols: int(p.Cols), Rows: int(p.Rows)},
		Current: p.Current, CreatedAt: p.CreatedAt.Time,
	}
}

// CurrentPack returns the user's live current sticker pack.
func (r *Repo) CurrentPack(ctx context.Context, user stickerbot.UserID) (stickerbot.Pack, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return stickerbot.Pack{}, err
	}
	p, err := r.q.GetCurrentPack(ctx, uid)
	if err != nil {
		return stickerbot.Pack{}, notFound("get current pack", err)
	}
	return toPack(p), nil
}

// Packs lists the user's live packs of a kind but the current one, newest first.
func (r *Repo) Packs(ctx context.Context, user stickerbot.UserID, kind stickerbot.Kind, limit, offset int) ([]stickerbot.Pack, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListPacksOfKind(ctx, ListPacksOfKindParams{
		UserID: uid, Kind: string(kind), MaxRows: int32(limit), SkipRows: int32(offset), //nolint:gosec // a page size and an offset within the user's packs
	})
	if err != nil {
		return nil, fmt.Errorf("list packs: %w", err)
	}
	out := make([]stickerbot.Pack, len(rows))
	for i, p := range rows {
		out[i] = toPack(p)
	}
	return out, nil
}

// CountPacks counts the packs that Packs lists.
func (r *Repo) CountPacks(ctx context.Context, user stickerbot.UserID, kind stickerbot.Kind) (int, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return 0, err
	}
	n, err := r.q.CountPacksOfKind(ctx, CountPacksOfKindParams{UserID: uid, Kind: string(kind)})
	if err != nil {
		return 0, fmt.Errorf("count packs: %w", err)
	}
	return int(n), nil
}

// Pack returns one of the user's live packs.
func (r *Repo) Pack(ctx context.Context, user stickerbot.UserID, id stickerbot.PackID) (stickerbot.Pack, error) {
	uid, pid, err := ids(user, id)
	if err != nil {
		return stickerbot.Pack{}, err
	}
	p, err := r.q.GetPack(ctx, GetPackParams{UserID: uid, ID: pid})
	if err != nil {
		return stickerbot.Pack{}, notFound("get pack", err)
	}
	return toPack(p), nil
}

// PackByName returns the user's live pack with this set name.
func (r *Repo) PackByName(ctx context.Context, user stickerbot.UserID, name string) (stickerbot.Pack, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return stickerbot.Pack{}, err
	}
	p, err := r.q.GetPackByName(ctx, GetPackByNameParams{UserID: uid, Name: name})
	if err != nil {
		return stickerbot.Pack{}, notFound("get pack by name", err)
	}
	return toPack(p), nil
}

// CreatePack stores a pack; a sticker pack becomes current and uses up the
// pending title, the pack it replaces is soft-deleted and the attempt that made
// a mosaic is committed, in one transaction.
func (r *Repo) CreatePack(ctx context.Context, np stickerbot.NewPack) (stickerbot.Pack, error) {
	uid, err := parseUUID(string(np.User))
	if err != nil {
		return stickerbot.Pack{}, err
	}
	var use pgtype.UUID
	if np.Use != "" {
		if use, err = parseUUID(string(np.Use)); err != nil {
			return stickerbot.Pack{}, err
		}
	}
	var out StickersPack
	err = inTx(ctx, r.pool, func(q *Queries) error {
		if use.Valid {
			if err := lockUse(ctx, q, uid, use); err != nil {
				return err
			}
		}
		if err := makeRoom(ctx, q, uid, np); err != nil {
			return err
		}
		out, err = q.InsertPack(ctx, InsertPackParams{
			UserID: uid, Kind: string(np.Kind), Name: np.Name, Title: np.Title,
			Count: int32(np.Count), Cols: int32(np.Grid.Cols), Rows: int32(np.Grid.Rows), //nolint:gosec // bounded by Telegram limits
			Current: np.Kind == stickerbot.KindStickers,
		})
		if err != nil {
			return fmt.Errorf("insert pack: %w", err)
		}
		if use.Valid {
			if err := q.CommitMosaicUse(ctx, CommitMosaicUseParams{ID: use, PackID: out.ID}); err != nil {
				return fmt.Errorf("commit mosaic use: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return stickerbot.Pack{}, err
	}
	return toPack(out), nil
}

// makeRoom soft-deletes the pack a new one replaces and, for a sticker pack,
// clears the current one and the pending title.
func makeRoom(ctx context.Context, q *Queries, uid pgtype.UUID, np stickerbot.NewPack) error {
	if np.Replaces != "" {
		replaced, err := parseUUID(string(np.Replaces))
		if err != nil {
			return err
		}
		if err := q.SoftDeletePack(ctx, SoftDeletePackParams{UserID: uid, ID: replaced}); err != nil {
			return fmt.Errorf("delete replaced pack: %w", err)
		}
	}
	if np.Kind != stickerbot.KindStickers {
		return nil
	}
	if err := q.ClearCurrentPack(ctx, uid); err != nil {
		return fmt.Errorf("clear current pack: %w", err)
	}
	if err := q.SetNextTitle(ctx, SetNextTitleParams{UserID: uid}); err != nil {
		return fmt.Errorf("clear pending title: %w", err)
	}
	return nil
}

// SetPackCount stores how many items the pack holds.
func (r *Repo) SetPackCount(ctx context.Context, user stickerbot.UserID, id stickerbot.PackID, n int) error {
	uid, pid, err := ids(user, id)
	if err != nil {
		return err
	}
	if err := r.q.SetPackCount(ctx, SetPackCountParams{UserID: uid, ID: pid, Count: int32(n)}); err != nil { //nolint:gosec // bounded by Telegram limits
		return fmt.Errorf("set pack count: %w", err)
	}
	return nil
}

// SetPackTitle stores the title of one of the user's live packs.
func (r *Repo) SetPackTitle(ctx context.Context, user stickerbot.UserID, id stickerbot.PackID, title string) error {
	uid, pid, err := ids(user, id)
	if err != nil {
		return err
	}
	n, err := r.q.SetPackTitle(ctx, SetPackTitleParams{UserID: uid, ID: pid, Title: title})
	if err != nil {
		return fmt.Errorf("set pack title: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("set pack title: %w", stickerbot.ErrNotFound)
	}
	return nil
}

// OtherStickerTitles lists the titles of the user's sticker packs but one,
// deleted packs included.
func (r *Repo) OtherStickerTitles(ctx context.Context, user stickerbot.UserID, id stickerbot.PackID) ([]string, error) {
	uid, pid, err := ids(user, id)
	if err != nil {
		return nil, err
	}
	titles, err := r.q.ListOtherStickerTitles(ctx, ListOtherStickerTitlesParams{UserID: uid, ID: pid})
	if err != nil {
		return nil, fmt.Errorf("list sticker pack titles: %w", err)
	}
	return titles, nil
}

// SetCurrentPack moves "current" to a live sticker pack and clears the pending
// title, in one transaction.
func (r *Repo) SetCurrentPack(ctx context.Context, user stickerbot.UserID, id stickerbot.PackID) error {
	uid, pid, err := ids(user, id)
	if err != nil {
		return err
	}
	return inTx(ctx, r.pool, func(q *Queries) error {
		if err := q.ClearCurrentPack(ctx, uid); err != nil {
			return fmt.Errorf("clear current pack: %w", err)
		}
		n, err := q.MakePackCurrent(ctx, MakePackCurrentParams{UserID: uid, ID: pid})
		if err != nil {
			return fmt.Errorf("make pack current: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("make pack current: %w", stickerbot.ErrNotFound) // rolls back the clear
		}
		if err := q.SetNextTitle(ctx, SetNextTitleParams{UserID: uid}); err != nil {
			return fmt.Errorf("clear pending title: %w", err)
		}
		return nil
	})
}

// DeletePack forgets the pack; Telegram's set is deleted by the caller.
func (r *Repo) DeletePack(ctx context.Context, user stickerbot.UserID, id stickerbot.PackID) error {
	uid, pid, err := ids(user, id)
	if err != nil {
		return err
	}
	if err := r.q.SoftDeletePack(ctx, SoftDeletePackParams{UserID: uid, ID: pid}); err != nil {
		return fmt.Errorf("delete pack: %w", err)
	}
	return nil
}

func ids(user stickerbot.UserID, id stickerbot.PackID) (pgtype.UUID, pgtype.UUID, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, err
	}
	pid, err := parseUUID(string(id))
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, err
	}
	return uid, pid, nil
}
