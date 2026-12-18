// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

/*
Package parse contains parser tooling to parse SQL statements and comments to
extract specific sequences of statements.

This package is internal because its unclear how useful this package is to
potential consumers; its primary purpose is to parse SQL statements with
comments which act as markers for schema migrations.
*/
package parse
