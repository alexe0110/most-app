// Command docsgen writes the reference docs in docs/generated from the code:
// the database schema from the goose migrations, the environment variables read
// by config.Load, the bot command menu and the package import map.
//
// Run it with make docs; CI fails when its output differs from the committed files.
package main
