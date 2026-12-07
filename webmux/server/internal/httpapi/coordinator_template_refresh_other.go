//go:build !unix

package httpapi

import "context"

func refreshManagedCoordinationTemplate(context.Context, string, string, string, string, func() error) (bool, error) {
	return false, nil
}
