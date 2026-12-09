//go:build !linux

package executiondomain

import "context"

type Observation struct{}

func Observe(context.Context, Identity) (*Observation, error)       { return nil, ErrUnsupported }
func ObserveFrozen(context.Context, Identity) (*Observation, error) { return nil, ErrUnsupported }
func (*Observation) Identity() Identity                             { return Identity{} }
func (*Observation) Check() error                                   { return ErrUnsupported }
func (*Observation) CheckFrozen() error                             { return ErrUnsupported }
func (*Observation) Close() error                                   { return nil }
