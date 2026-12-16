/*
Package pgcheck checks migrations for statements which PostgreSQL refuses to
run inside a transaction block, such as CREATE INDEX CONCURRENTLY, without a
database. Call Check in a test so that these are reported before a migration
reaches a database, where it would fail.
*/
package pgcheck
