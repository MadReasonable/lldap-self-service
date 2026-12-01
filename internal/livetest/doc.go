// Package livetest runs the service's code against a real LLDAP and
// Authelia, so that what the unit tests' fakes assume is checked against the
// real thing. It holds only tests, which are skipped unless a target is
// given; live_test.go says how.
package livetest
