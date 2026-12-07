package coordinationclient

import (
	"context"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

const NativeCandidateHeader = "X-Webmux-Native-Candidate"

type nativeCandidateKey struct{}

// WithNativeCandidate carries an untrusted hint, never identity or authority.
// The server must prove the exact native registration using a fresh challenge.
func WithNativeCandidate(ctx context.Context, thread string) context.Context {
	if !workerbinding.ValidThread(thread) {
		return ctx
	}
	return context.WithValue(ctx, nativeCandidateKey{}, thread)
}
func nativeCandidate(ctx context.Context) string {
	value, _ := ctx.Value(nativeCandidateKey{}).(string)
	return value
}
