package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Kinds of link between two work items.
const (
	// LinkBuildsOn says the from item builds on (extends, enhances, continues) the to item.
	LinkBuildsOn = "builds_on"
	// LinkRelatedTo says the two items relate strongly; it has no direction.
	LinkRelatedTo = "related_to"
)

// States of a link.
const (
	// LinkSuggested is a link the cheap model proposed and the owner has not kept yet.
	LinkSuggested = "suggested"
	// LinkConfirmed is a link the owner made or kept.
	LinkConfirmed = "confirmed"
)

// Sources of a link.
const (
	// LinkSourceHaiku is a link the cheap model suggested.
	LinkSourceHaiku = "haiku"
	// LinkSourceOwner is a link the owner made.
	LinkSourceOwner = "owner"
)

// ErrLinkExists is returned when the two items are already linked, whatever the kind or direction.
var ErrLinkExists = errors.New("these two are already linked")

// ItemLink joins two work items (commissions or errands). A builds_on link reads from builds on to;
// a related_to link reads the same both ways.
type ItemLink struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	FromKind string `json:"from_kind"`
	FromID   string `json:"from_id"`
	ToKind   string `json:"to_kind"`
	ToID     string `json:"to_id"`
	// Pair is the two ids sorted and joined with "|"; it is unique, so a pair links once.
	Pair   string `json:"pair"`
	State  string `json:"state"`
	Source string `json:"source"`
	// Reason is why the model suggested the link; Model is the model that did.
	Reason      string     `json:"reason"`
	Model       string     `json:"model"`
	CreatedAt   time.Time  `json:"created_at"`
	ConfirmedAt *time.Time `json:"confirmed_at,omitempty"`
}

const (
	linkCols      = `id, kind, from_kind, from_id, to_kind, to_id, pair, state, source, reason, model, created_at, confirmed_at`
	linkOrder     = ` ORDER BY created_at, id`
	deleteLinksOf = `DELETE FROM item_links WHERE from_id = ?1 OR to_id = ?1`
)

func linkPair(a, b string) string {
	if b < a {
		a, b = b, a
	}
	return a + "|" + b
}

func scanLink(sc rowScanner) (ItemLink, error) {
	var l ItemLink
	var created int64
	var confirmed sql.NullInt64
	if err := sc.Scan(&l.ID, &l.Kind, &l.FromKind, &l.FromID, &l.ToKind, &l.ToID, &l.Pair, &l.State, &l.Source, &l.Reason, &l.Model, &created, &confirmed); err != nil {
		return ItemLink{}, err
	}
	l.CreatedAt = time.UnixMilli(created)
	if confirmed.Valid {
		at := time.UnixMilli(confirmed.Int64)
		l.ConfirmedAt = &at
	}
	return l, nil
}

func validLink(l ItemLink) error {
	switch {
	case l.ID == "":
		return errors.New("a link needs an id")
	case l.FromID == "" || l.ToID == "" || l.FromKind == "" || l.ToKind == "":
		return errors.New("a link needs both items, each with its kind")
	case l.FromID == l.ToID:
		return errors.New("an item cannot link to itself")
	case l.Kind != LinkBuildsOn && l.Kind != LinkRelatedTo:
		return fmt.Errorf("unknown link kind %q", l.Kind)
	case l.State != LinkSuggested && l.State != LinkConfirmed:
		return fmt.Errorf("unknown link state %q", l.State)
	case l.Source != LinkSourceHaiku && l.Source != LinkSourceOwner:
		return fmt.Errorf("unknown link source %q", l.Source)
	}
	return nil
}

// AddLink stores a new link and returns it as stored. It sets the pair and the creation time (and the
// confirmation time of a confirmed link). Two items already linked are ErrLinkExists.
func (s *Store) AddLink(l ItemLink) (ItemLink, error) {
	if err := validLink(l); err != nil {
		return ItemLink{}, err
	}
	l.Pair = linkPair(l.FromID, l.ToID)
	l.CreatedAt = time.UnixMilli(time.Now().UnixMilli())
	l.ConfirmedAt = nil
	var confirmed sql.NullInt64
	if l.State == LinkConfirmed {
		at := l.CreatedAt
		l.ConfirmedAt = &at
		confirmed = sql.NullInt64{Int64: at.UnixMilli(), Valid: true}
	}
	_, err := s.DB.Exec(`INSERT INTO item_links(`+linkCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		l.ID, l.Kind, l.FromKind, l.FromID, l.ToKind, l.ToID, l.Pair, l.State, l.Source, l.Reason, l.Model, l.CreatedAt.UnixMilli(), confirmed)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: item_links.pair") {
		return ItemLink{}, ErrLinkExists
	}
	if err != nil {
		return ItemLink{}, fmt.Errorf("adding link %s: %w", l.ID, err)
	}
	return l, nil
}

// GetLink loads one link; a missing id is an error that matches sql.ErrNoRows.
func (s *Store) GetLink(id string) (ItemLink, error) {
	l, err := scanLink(s.DB.QueryRow(`SELECT `+linkCols+` FROM item_links WHERE id = ?`, id))
	if err != nil {
		return ItemLink{}, fmt.Errorf("loading link %s: %w", id, err)
	}
	return l, nil
}

// LinksOf lists the links that have itemID at either end, oldest first.
func (s *Store) LinksOf(itemID string) ([]ItemLink, error) {
	return s.queryLinks(`SELECT `+linkCols+` FROM item_links WHERE from_id = ?1 OR to_id = ?1`+linkOrder, itemID)
}

// ListLinks lists every link, oldest first.
func (s *Store) ListLinks() ([]ItemLink, error) {
	return s.queryLinks(`SELECT ` + linkCols + ` FROM item_links` + linkOrder)
}

func (s *Store) queryLinks(q string, args ...any) ([]ItemLink, error) {
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("listing links: %w", err)
	}
	defer rows.Close()
	var out []ItemLink
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, fmt.Errorf("reading a link: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ConfirmLink makes a suggested link confirmed at at and returns it as stored. The bool says whether
// it changed: confirming a confirmed link changes nothing and is not an error. A missing id is an
// error that matches sql.ErrNoRows.
func (s *Store) ConfirmLink(id string, at time.Time) (ItemLink, bool, error) {
	res, err := s.DB.Exec(`UPDATE item_links SET state = ?, confirmed_at = ? WHERE id = ? AND state = ?`,
		LinkConfirmed, at.UnixMilli(), id, LinkSuggested)
	if err != nil {
		return ItemLink{}, false, fmt.Errorf("confirming link %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return ItemLink{}, false, fmt.Errorf("confirming link %s: %w", id, err)
	}
	l, err := s.GetLink(id)
	return l, n > 0, err
}

// DeleteLink removes one link; a missing id is an error that matches sql.ErrNoRows.
func (s *Store) DeleteLink(id string) error {
	res, err := s.DB.Exec(`DELETE FROM item_links WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("deleting link %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("deleting link %s: %w", id, err)
	}
	if n == 0 {
		return fmt.Errorf("deleting link %s: %w", id, sql.ErrNoRows)
	}
	return nil
}

// DeleteLinksOf removes every link that has itemID at either end.
func (s *Store) DeleteLinksOf(itemID string) error {
	if _, err := s.DB.Exec(deleteLinksOf, itemID); err != nil {
		return fmt.Errorf("deleting the links of %s: %w", itemID, err)
	}
	return nil
}
