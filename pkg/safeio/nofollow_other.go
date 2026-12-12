//go:build !unix

package safeio

// oNoFollow is unavailable off unix; callers still Lstat before opening.
const oNoFollow = 0
