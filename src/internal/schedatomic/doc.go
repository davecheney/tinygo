// Package schedatomic provides integers that are atomic only when goroutines can
// run in parallel. Do not share them with interrupt handlers.
package schedatomic
