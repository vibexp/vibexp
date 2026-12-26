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
//   - With credentials for B while B is suspended (#1780). Everything that names a
//     team or an organization has to be refused, and a key or token always.
//   - With a credential for B. These calls have to work: they prove that the
//     suite would see something of B if it were there.
//
// No call of the first two kinds may return anything of B, change a row of B or
// send anything of B to a provider or an agent. One thing is written on purpose:
// a refusal, in the audit log of the organization it was aimed at.
//
// Where something other than a membership lets the caller in, comparing with an
// unknown identifier says nothing: an address, a link, a signature or the right to
// administer the instance. grants.check covers those operations one by one, and
// the caller's default team and references between prompts.
//
// At the end the suite purges B the way a scheduled deletion does, and no table
// may keep a row of it.
//
// The operations come from the OpenAPI bundle and the tools from the running
// server. A new one is covered without a change here, or the suite fails and
// says what it needs: a record to seed, a value to send, or a reason why it is
// exempt. The same goes for a new table, and for a control that shows nothing.
//
// What the suite does not show:
//
//   - Exempt operations, above all the instance administration, which covers every
//     organization on purpose. See exempt.
//   - Routes outside the OpenAPI document: the OAuth server, its consent page and
//     the frontend.
//   - Jobs that run on a schedule, the queue of embeddings, the content of emails,
//     and what a further page of a list returns for the cursor of another one.
//   - Times and random values, which it ignores. One time depends on B on purpose:
//     knowledge_loop in /auth/me holds two times of the person's own use, in
//     whichever organization that was.
//   - What the operations in restControls do after they succeed. They fail for a
//     member of B as well, most of them because they need GitHub, so it only shows
//     that B's identifiers and unknown ones get the same refusal.
//   - Slugs and names of B in fields that take free text, other than a team's name
//     and a prompt that another one refers to.
//
// The tests need PostgreSQL and carry the integration build tag.
package isolation
