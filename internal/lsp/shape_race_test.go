//go:build race

package lsp_test

// The race detector slows this code about tenfold.
const slowdown = 10
