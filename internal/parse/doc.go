// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

/*
Package parse splits SQL source into statements, and reads the "+migrate"
directives in its comments, which divide a migration into sections.

The package is internal because its only purpose is to read migration files,
and it is unclear whether it is useful elsewhere.
*/
package parse
