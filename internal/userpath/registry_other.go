//go:build !windows

package userpath

// User is the user's Path value, which only Windows has; Mac and Linux get
// a link instead.
var User Store

// Broadcast tells running programs the user's environment changed, which
// only Windows does.
var Broadcast = func() {}
