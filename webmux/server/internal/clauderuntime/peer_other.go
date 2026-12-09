//go:build !linux

package clauderuntime

import "context"

type Catalog struct{}

func New(Enrollment) (*Catalog, error) { return nil, ErrUnavailable }
func (*Catalog) Read(context.Context, string, string, func() error) (Snapshot, error) {
	return Snapshot{}, ErrUnavailable
}
func (*Catalog) SendAdvice(context.Context, string, Snapshot, string, string, func() error) (Advice, error) {
	return Advice{}, ErrNotDispatched
}
func (*Catalog) Receipt(context.Context, string, Snapshot, Advice, string, func() error) (Evidence, error) {
	return Evidence{}, ErrUnavailable
}
func (*Catalog) ReceiptPage(context.Context, string, Snapshot, Advice, string, string, func() error) (Evidence, *string, error) {
	return Evidence{}, nil, ErrUnavailable
}
func (*Catalog) History(context.Context, string, Snapshot, func() error) (History, error) {
	return History{}, ErrUnavailable
}
func PrepareAdvice(string, string) (Advice, error) { return Advice{}, ErrNotDispatched }
