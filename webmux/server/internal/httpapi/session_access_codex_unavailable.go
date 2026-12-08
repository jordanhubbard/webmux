package httpapi

import (
	"context"
	"encoding/json"
)

type unavailableCodexCatalog struct{}

func (unavailableCodexCatalog) Current() error { return errCodexUnavailable }
func (unavailableCodexCatalog) Close() error   { return nil }
func (unavailableCodexCatalog) Check(string, func() error) (string, error) {
	return "", errCodexUnavailable
}
func (unavailableCodexCatalog) ActivityHints() <-chan struct{} { return nil }
func (unavailableCodexCatalog) Inventory(ctx context.Context, owner string, assert func() error) (codexNativeInventory, error) {
	return codexNativeInventory{}, errCodexUnavailable
}
func (unavailableCodexCatalog) Loaded(ctx context.Context, owner string, assert func() error) (codexNativeInventory, error) {
	return codexNativeInventory{}, errCodexUnavailable
}
func (unavailableCodexCatalog) Activity(ctx context.Context, owner string, assert func() error) (codexActivitySnapshot, error) {
	return codexActivitySnapshot{}, errCodexUnavailable
}
func (unavailableCodexCatalog) List(ctx context.Context, owner string, cursor string, assert func() error) (codexNativePage, error) {
	return codexNativePage{}, errCodexUnavailable
}
func (unavailableCodexCatalog) Read(ctx context.Context, owner string, id string, assert func() error) (codexNativeThread, string, error) {
	return codexNativeThread{}, "", errCodexUnavailable
}
func (unavailableCodexCatalog) Queue(ctx context.Context, owner string, t codexNativeThread, id, text string, assert func() error) error {
	return errCodexUnavailable
}
func (unavailableCodexCatalog) QueueObserved(ctx context.Context, owner string, t codexNativeThread, id, text string, assert func() error) (codexMessageObservation, error) {
	return codexMessageObservation{}, errCodexUnavailable
}
func (unavailableCodexCatalog) Evidence(ctx context.Context, owner string, id, cursor string, assert func() error) ([]codexQueueEvidence, *string, error) {
	return nil, nil, errCodexUnavailable
}
func (unavailableCodexCatalog) PendingReviews(ctx context.Context, owner string, id string, assert func() error) ([]codexNativeReview, error) {
	return nil, errCodexUnavailable
}
func (unavailableCodexCatalog) RespondReview(ctx context.Context, owner string, id, review string, result json.RawMessage, assert func() error) (codexNativeReview, error) {
	return codexNativeReview{}, errCodexUnavailable
}
func (unavailableCodexCatalog) CreateIndependent(ctx context.Context, owner string, cwd string, assert func() error) (codexNativeThread, error) {
	return codexNativeThread{}, errCodexUnavailable
}
func (unavailableCodexCatalog) Items(ctx context.Context, owner string, t codexNativeThread, cursor string, assert func() error) (codexTranscriptPage, error) {
	return codexTranscriptPage{}, errCodexUnavailable
}
func (unavailableCodexCatalog) Task(ctx context.Context, owner string, t codexNativeThread, assert func() error) (json.RawMessage, error) {
	return nil, errCodexUnavailable
}
func (unavailableCodexCatalog) CoordinatorTask(ctx context.Context, owner string, t codexNativeThread, assert func() error) (nativeCoordinatorTask, error) {
	return nativeCoordinatorTask{}, errCodexUnavailable
}
func (unavailableCodexCatalog) CoordinatorReadback(ctx context.Context, owner string, t codexNativeThread, assert func() error) (nativeCoordinatorTask, error) {
	return nativeCoordinatorTask{}, errCodexUnavailable
}

var _ completeCodexCatalog = unavailableCodexCatalog{}
