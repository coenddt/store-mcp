package storemcp

import gostore "github.com/coenddt/go-store"

// GoStoreDescriber adapts the typed go-store AI projection to the protocol's
// any-returning port. Explicit conversion is required because Go methods do
// not support return-type covariance.
type GoStoreDescriber struct{ Store *gostore.Store }

// DescribeForAI implements Describer.
func (d GoStoreDescriber) DescribeForAI(actx *gostore.Context) (any, error) {
	return d.Store.DescribeForAI(actx)
}

var _ Describer = GoStoreDescriber{}
