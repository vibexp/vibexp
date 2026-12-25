// Package isolation holds the cross-organization isolation suite (#1778): the
// tests that must pass before an instance may have a second organization.
//
// The suite boots the real server on a test database with two organizations, A
// and B, and seeds both with the same kinds of records. It then calls every
// REST operation that is not exempt, every MCP tool and the MCP prompts:
//
//   - With a credential for A and identifiers of B. The answer has to be the one
//     an unknown identifier gets.
//   - About A alone, with B there, with B as the default organization, and
//     without B. The answer has to be the same each time.
//   - With a credential for B. These calls have to work: they prove that the
//     suite would see something of B if it were there.
//
// No call of the first two kinds may return anything of B, change a row of B or
// send anything of B to a provider or an agent.
//
// The operations come from the OpenAPI bundle and the tools from the running
// server. A new one is covered without a change here, or the suite fails and
// says what it needs: a record to seed, a value to send, or a reason why it is
// exempt. The same goes for a new table.
//
// What the suite does not show:
//
//   - Times and random values are ignored, so a time that depends on B goes
//     unnoticed. One does, on purpose: knowledge_loop in /auth/me holds two times
//     of the person's own use, in whichever organization that was.
//   - The operations in restControls fail for a member of B as well, most of them
//     because they need GitHub. For these it only shows that B's identifiers and
//     unknown ones get the same refusal.
//   - Jobs that run on a schedule are not started.
//
// The tests need PostgreSQL and carry the integration build tag.
package isolation
