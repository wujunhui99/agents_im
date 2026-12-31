package model

import (
	"strings"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
)

// Seq is a conversation-local monotonic message sequence number. Seq 0 is the
// "not assigned yet" value on a message and a legal read watermark (nothing has
// been read); every persisted message has Seq >= 1.
type Seq int64

// NewSeq validates a persisted sequence number (>= 1).
func NewSeq(value int64) (Seq, error) {
	if value <= 0 {
		return 0, domainerrors.InvalidArgument("seq must be a positive integer")
	}
	return Seq(value), nil
}

// NewWatermark validates a read watermark (>= 0).
func NewWatermark(value int64) (Seq, error) {
	if value < 0 {
		return 0, domainerrors.InvalidArgument("has_read_seq must be greater than or equal to 0")
	}
	return Seq(value), nil
}

func (s Seq) Int64() int64 { return int64(s) }

// Assigned reports whether the sequence number has been allocated.
func (s Seq) Assigned() bool { return s > 0 }

// Next returns the following sequence number (only meaningful for assigned
// values).
func (s Seq) Next() Seq { return s + 1 }

// SeqRange is a contiguous, inclusive range of conversation seqs handed out to
// one write batch. The first value is always >= 1 and last >= first.
type SeqRange struct {
	first Seq
	last  Seq
}

// NewSeqRange validates an inclusive range.
func NewSeqRange(first, last int64) (SeqRange, error) {
	if first <= 0 {
		return SeqRange{}, domainerrors.InvalidArgument("seq range must start at a positive seq")
	}
	if last < first {
		return SeqRange{}, domainerrors.InvalidArgument("seq range end must not precede its start")
	}
	return SeqRange{first: Seq(first), last: Seq(last)}, nil
}

// RangeFromUpperBound derives the range [upper-count+1, upper] that a store
// returns from one "reserve count seqs" statement. It is pure so the write path
// can assert the invariant without a database.
func RangeFromUpperBound(upper int64, count int) (SeqRange, error) {
	if count <= 0 {
		return SeqRange{}, domainerrors.InvalidArgument("seq allocation count must be positive")
	}
	if upper < int64(count) {
		return SeqRange{}, domainerrors.InvalidArgument("seq upper bound must cover the requested count")
	}
	return NewSeqRange(upper-int64(count)+1, upper)
}

func (o Order) String() string { return string(o) }

func (r SeqRange) First() Seq { return r.first }

func (r SeqRange) Last() Seq { return r.last }

// Count is the number of seqs in the range.
func (r SeqRange) Count() int { return int(r.last - r.first + 1) }

// IsZero reports an unset range.
func (r SeqRange) IsZero() bool { return r.first == 0 && r.last == 0 }

// At returns the i-th seq of the range (0-based).
func (r SeqRange) At(index int) (Seq, error) {
	if index < 0 || index >= r.Count() {
		return 0, domainerrors.InvalidArgument("seq range index out of bounds")
	}
	return r.first + Seq(index), nil
}

// Order is the pull order of a message page.
type Order string

const (
	OrderAsc  Order = "asc"
	OrderDesc Order = "desc"
)

// ParseOrder normalises the pull order, defaulting to ascending.
func ParseOrder(value string) (Order, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return OrderAsc, nil
	}
	switch Order(value) {
	case OrderAsc, OrderDesc:
		return Order(value), nil
	default:
		return "", domainerrors.InvalidArgument("order must be asc or desc")
	}
}

// PullRange is the normalised, user-facing range of one pull request.
type PullRange struct {
	FromSeq Seq
	ToSeq   Seq
	Limit   int
	Order   Order
}

const (
	defaultPullLimit = 50
	maxPullLimit     = 500
)

// NormalizePullRange validates and normalises a pull request's paging window.
func NormalizePullRange(fromSeq, toSeq int64, limit int, order string) (PullRange, error) {
	if fromSeq < 0 {
		return PullRange{}, domainerrors.InvalidArgument("from_seq must be greater than or equal to 0")
	}
	if toSeq < 0 {
		return PullRange{}, domainerrors.InvalidArgument("to_seq must be greater than or equal to 0")
	}
	if limit < 0 {
		return PullRange{}, domainerrors.InvalidArgument("limit must be greater than or equal to 0")
	}
	if fromSeq == 0 {
		fromSeq = 1
	}
	if limit == 0 {
		limit = defaultPullLimit
	}
	if limit > maxPullLimit {
		limit = maxPullLimit
	}
	parsedOrder, err := ParseOrder(order)
	if err != nil {
		return PullRange{}, err
	}
	return PullRange{
		FromSeq: Seq(fromSeq),
		ToSeq:   Seq(toSeq),
		Limit:   limit,
		Order:   parsedOrder,
	}, nil
}
