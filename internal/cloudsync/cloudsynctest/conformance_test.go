//go:build integration

package cloudsynctest

import (
	"testing"

	"github.com/nickreck/guild/cloudapi/conformance"
)

// The fake keeps the contract the real service keeps, so the client tests that run against it
// test the client against the service.
func TestConformance(t *testing.T) { conformance.Run(t, serve) }
