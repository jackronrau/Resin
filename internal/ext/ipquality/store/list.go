package store

import (
	"fmt"
	"strings"
)

type ListQuery struct {
	MinScore *int
	MaxScore *int
	Usage    []string
	Native   *bool
	Country  string
	ASN      *int
	Status   string

	// Nil IPs disables the IP filter. An empty set matches nothing.
	IPs []string
	// The default order is IP ascending. Null sort values come last.
	SortBy    string
	SortOrder string
	// A zero limit returns all matches after Offset.
	Limit  int
	Offset int
}

// List returns a page of records and the total number of matches before pagination.
func (s *Store) List(query ListQuery) ([]Record, int, error) {
	order, err := listOrder(query.SortBy, query.SortOrder)
	if err != nil {
		return nil, 0, err
	}
	if query.Limit < 0 || query.Offset < 0 {
		return nil, 0, fmt.Errorf("limit and offset must be non-negative")
	}
	limit := query.Limit
	if limit == 0 {
		limit = -1 // SQLite's unlimited row count, with OFFSET still applied.
	}

	where, args := listFilters(query)
	// Count and fetch in one transaction so concurrent writes cannot change the page's total.
	tx, err := s.db.Begin()
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()

	var total int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM ext_ip_quality`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.Query(`SELECT `+recordColumns+` FROM ext_ip_quality`+where+
		` ORDER BY `+order+` LIMIT ? OFFSET ?`, append(args, limit, query.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Record{}
	for rows.Next() {
		record, err := scanRecord(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, *record)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, tx.Commit()
}

func listOrder(sortBy, sortOrder string) (string, error) {
	var direction string
	switch strings.ToLower(sortOrder) {
	case "", "asc":
		direction = " ASC"
	case "desc":
		direction = " DESC"
	default:
		return "", fmt.Errorf("invalid sort order %q", sortOrder)
	}

	var column string
	switch sortBy {
	case "":
		return "ip ASC", nil
	case "score", "country", "asn":
		column = sortBy
	case "checked_at":
		column = "checked_at_ns"
	default:
		return "", fmt.Errorf("invalid sort key %q", sortBy)
	}
	return column + direction + " NULLS LAST, ip ASC", nil
}

func listFilters(query ListQuery) (string, []any) {
	var filters []string
	var args []any
	add := func(condition string, value any) {
		filters = append(filters, condition)
		args = append(args, value)
	}
	if query.MinScore != nil {
		add("score >= ?", *query.MinScore)
	}
	if query.MaxScore != nil {
		add("score <= ?", *query.MaxScore)
	}
	if len(query.Usage) != 0 {
		add("usage IN (SELECT value FROM json_each(?))", stringArrayJSON(query.Usage))
	}
	if query.Native != nil {
		add("is_native = ?", *query.Native)
	}
	if query.Country != "" {
		add("country = ?", query.Country)
	}
	if query.ASN != nil {
		add("asn = ?", *query.ASN)
	}
	if query.Status != "" {
		add("status = ?", query.Status)
	}
	if query.IPs != nil {
		add("ip IN (SELECT value FROM json_each(?))", stringArrayJSON(query.IPs))
	}
	if len(filters) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(filters, " AND "), args
}
