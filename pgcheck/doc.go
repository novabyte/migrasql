/*
Package pgcheck checks migrations, without a database, for statements which
PostgreSQL refuses to run inside a transaction block, such as CREATE INDEX
CONCURRENTLY. Call Check in a test so that these are reported before a
migration reaches a database, where it would fail.
*/
package pgcheck
