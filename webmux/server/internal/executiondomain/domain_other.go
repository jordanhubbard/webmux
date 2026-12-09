//go:build !linux

package executiondomain

import "context"

type Domain struct{}

func Launch(context.Context, Spec) (*Domain, error)       { return nil, ErrUnsupported }
func (*Domain) Identity() Identity                        { return Identity{} }
func (*Domain) Freeze(context.Context) error              { return ErrUnsupported }
func (*Domain) CheckFrozen() error                        { return ErrUnsupported }
func (*Domain) Stop(context.Context) (StopReceipt, error) { return StopReceipt{}, ErrUnsupported }
func (*Domain) Close() error                              { return nil }

func Preflight(context.Context) error { return ErrUnsupported }
