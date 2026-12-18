// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

/*
Package pgcheck finds statements in migrations which PostgreSQL refuses to run
inside a transaction block, such as CREATE INDEX CONCURRENTLY. It needs no
database, so call Check in a test to catch them before a migration fails on a
database.
*/
package pgcheck
