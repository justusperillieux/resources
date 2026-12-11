// Package resources provides neutral contracts for discovering, selecting
// and claiming compute resources.
//
// A Driver discovers Descriptors from one provider; a Collector combines
// drivers into an Inventory with bounded concurrency. Select chooses the
// best available descriptor for a Request by facts, capacity and score
// rules, using package selection.
//
// A Claim records that an owner holds a resource with a set of Rights under
// a fencing token. A ClaimStore persists claims and enforces one active
// claim per resource and strictly increasing fences; packages
// backend/memory and backend/bolt implement it. An Allocator selects a
// resource, acquires its distributed-coordination lease and persists a
// claim, and releases the claim when the lease ends.
//
// Sub-packages hand claims to other owners (handoff), configure hosts with
// systemd units (host) and run guest bootstrap steps (bootstrap). The module
// contains no vendor drivers and no external APIs. Errors wrap the sentinel
// errors of this package; test for them with errors.Is.
package resources
