// Package query exposes the v1 Run listing contract. SDK events are not a v1 list source.
package query

import "github.com/resonaaaaa/AgentScope/runquery"

const DefaultLimit = runquery.DefaultLimit

type RunCursor = runquery.RunCursor
type RunPage = runquery.RunPage
type RunFilter = runquery.RunFilter
type RunLister = runquery.RunLister
