/*
Package parse contains parser tooling to parse SQL statements and comments to
extract specific sequences of statements.

This package is internal because its unclear how useful this package is to
potential consumers; its primary purpose is to parse SQL statements with
comments which act as markers for schema migrations.
*/

package parse
