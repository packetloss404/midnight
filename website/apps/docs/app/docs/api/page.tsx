import { CodeBlock } from "../CodeBlock";
import { Callout, DefinitionGrid, DocsHero, DocsSection, Pager, Steps } from "../DocsContent";
import { DocsShell } from "../DocsShell";
import { docsMetadata } from "../metadata";

export const metadata = docsMetadata(
  "/docs/api",
  "API reference",
  "Authenticate and call Midnight's v1alpha HTTP API with safe retries, concurrency, errors, and operation streams.",
);

const endpoints = [
  ["POST", "/auth/sessions", "Create a human session"],
  ["GET", "/auth/me", "Read the verified human principal"],
  ["GET · POST", "/projects", "List or create projects"],
  ["GET · POST", "/environments", "List or create environments"],
  ["GET · POST", "/services", "List or create services"],
  ["GET · PUT", "/services/{service_id}/environments/{environment_id}/config", "Read or replace service configuration"],
  ["GET · POST", "/services/{service_id}/environments/{environment_id}/variables", "List metadata or create a write-only variable"],
  ["POST", "/services/{id}/deployments", "Queue a digest-pinned image deployment"],
  ["POST", "/services/{id}/up", "Upload source and queue a build"],
  ["GET", "/operations/{id}", "Read authoritative operation state"],
  ["GET", "/operations/{id}/events", "Read or stream operation events"],
  ["GET", "/operations/{id}/logs", "Read backed operation logs"],
] as const;

export default function APIPage() {
  return (
    <DocsShell
      current="/docs/api"
      toc={[
        { href: "#overview", label: "Overview" },
        { href: "#contract", label: "OpenAPI contract" },
        { href: "#authentication", label: "Authentication" },
        { href: "#request", label: "First request" },
        { href: "#reliability", label: "Safe mutations" },
        { href: "#operations", label: "Operations and events" },
        { href: "#endpoints", label: "Endpoint map" },
        { href: "#errors", label: "Errors and pagination" },
      ]}
    >
      <DocsHero
        eyebrow="HTTP API"
        title="Build automation against explicit contracts."
        description="Midnight's control plane is rooted at /api/v1alpha. Use the OpenAPI document served by the installation you call, authenticate with one declared credential class, and treat asynchronous operations as the source of progress truth."
        badges={["v1alpha", "OpenAPI 3.1", "RFC 9457", "SSE"]}
      />

      <DocsSection id="contract" eyebrow="SOURCE OF TRUTH" title="Generate from the installation, not this website.">
        <CodeBlock label="Download the current contract" code={`curl --fail-with-body \
  https://your-midnight.example/api/v1alpha/openapi.yaml \
  --output midnight-openapi.yaml`} />
        <p>The marketing site describes the product, while the served contract reflects the exact build installed on your host. Midnight is Railway-inspired, but it is not Railway API-compatible or a drop-in replacement.</p>
        <Callout title="v1alpha can evolve" tone="alpha">
          <p>Pin automation to a reviewed Midnight version, regenerate clients from that installation, and run contract tests before upgrading.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="authentication" eyebrow="AUTHORITY" title="Use one credential class for its intended routes.">
        <DefinitionGrid items={[
          { term: "Human session · midn_user_", detail: "Dashboard, CLI, and tenant APIs admitted by the user's current workspace and project grants." },
          { term: "Project automation · midn_sa_", detail: "Narrow CI deploy/source intake and same-project deployment or operation reads. It cannot manage installation settings." },
          { term: "Runtime agent", detail: "A secret bound to one agent ID and only its registration, heartbeat, desired-state, and status routes." },
          { term: "Installation recovery", detail: "Explicit break-glass compatibility for installation-wide operator routes; never a substitute for tenant access." },
        ]} />
        <p>Send accepted bearer credentials as <code>Authorization: Bearer &lt;token&gt;</code>. A token never widens itself or falls back to a different authority class.</p>
      </DocsSection>

      <DocsSection id="request" eyebrow="FIRST MUTATION" title="Create a project with a stable retry identity.">
        <CodeBlock label="Create project" code={`export MIDNIGHT_URL=https://your-midnight.example
export MIDNIGHT_TOKEN=midn_user_...
export REQUEST_KEY=project-payments-v1

curl --fail-with-body \
  -X POST "$MIDNIGHT_URL/api/v1alpha/projects" \
  -H "Authorization: Bearer $MIDNIGHT_TOKEN" \
  -H 'Content-Type: application/json' \
  -H "Idempotency-Key: $REQUEST_KEY" \
  --data '{
    "workspace_id": "wrk_example",
    "slug": "payments",
    "display_name": "Payments"
  }'`} />
        <Callout title="Use returned IDs" tone="note">
          <p>Store the opaque project, environment, service, deployment, and operation IDs returned by the API. Do not reconstruct them from slugs.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="reliability" eyebrow="RETRIES AND CONCURRENCY" title="Make ambiguous outcomes safe.">
        <DefinitionGrid items={[
          { term: "Idempotency-Key", code: true, detail: "A stable opaque identity for one logical mutation. Retry only the same concrete route and exact body with that key." },
          { term: "ETag", code: true, detail: "The strong version returned by a resource read." },
          { term: "If-Match", code: true, detail: "Required by compare-and-swap mutations. A stale value returns 412 rather than overwriting newer state." },
          { term: "202 Accepted", code: true, detail: "Durable asynchronous intake. Follow the returned operation; do not report the action as complete yet." },
        ]} />
        <CodeBlock label="Compare-and-swap update" code={`# A prior GET returned: ETag: "3"
VARIABLE_REQUEST_KEY=variable-rotation-v4
curl --fail-with-body \
  -X PATCH "$MIDNIGHT_URL/api/v1alpha/services/$SERVICE_ID/environments/$ENVIRONMENT_ID/variables/$VARIABLE_ID" \
  -H "Authorization: Bearer $MIDNIGHT_TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'If-Match: "3"' \
  -H "Idempotency-Key: $VARIABLE_REQUEST_KEY" \
  --data '{"expected_version":3,"value":"<new-value>"}'`} />
      </DocsSection>

      <DocsSection id="operations" eyebrow="ASYNC WORK" title="Poll or resume the operation stream.">
        <CodeBlock label="Operation state and SSE" code={`curl --fail-with-body \
  "$MIDNIGHT_URL/api/v1alpha/operations/$OPERATION_ID" \
  -H "Authorization: Bearer $MIDNIGHT_TOKEN"

curl -N \
  "$MIDNIGHT_URL/api/v1alpha/operations/$OPERATION_ID/events?after=0&stream=sse" \
  -H "Authorization: Bearer $MIDNIGHT_TOKEN"`} />
        <Steps items={[
          { title: "Persist the operation ID", detail: <p>It is the stable handle for status, events, logs, cancellation, and support evidence.</p> },
          { title: "Advance the cursor", detail: <p>Store the last event sequence and reconnect with <code>after</code> so a dropped stream can resume without pretending the gap did not occur.</p> },
          { title: "Wait for terminal state", detail: <p>Only <code>SUCCEEDED</code> proves the operation completed. Then verify the deployment, health, and route resources relevant to the action.</p> },
        ]} />
      </DocsSection>

      <DocsSection id="endpoints" eyebrow="HIGH-VALUE ROUTES" title="Start with the core resource path.">
        <div className="docs-endpoint-table">
          <table>
            <caption className="sr-only">Featured Midnight API endpoints</caption>
            <thead>
              <tr><th>Method</th><th>Path</th><th>Purpose</th></tr>
            </thead>
            <tbody>
              {endpoints.map(([method, path, summary]) => (
                <tr key={`${method}-${path}`}>
                  <td><span>{method}</span></td>
                  <td><code>/api/v1alpha{path}</code></td>
                  <td>{summary}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </DocsSection>

      <DocsSection id="errors" eyebrow="PROBLEM DETAILS" title="Branch on code, preserve request_id.">
        <p>Errors use <code>application/problem+json</code> with a stable machine-readable <code>code</code>, HTTP status, human detail, and <code>request_id</code>. Branch on the code rather than parsing message text.</p>
        <CodeBlock label="Precondition failure" language="json" code={`{
  "type": "https://midnight.dev/docs/errors#PRECONDITION_FAILED",
  "title": "Precondition failed",
  "status": 412,
  "detail": "If-Match does not match the current resource version.",
  "code": "PRECONDITION_FAILED",
  "request_id": "req_example"
}`} />
        <Callout title="Cursors are opaque" tone="operator">
          <p>Use the returned <code>next_cursor</code> unchanged with the same filters and page size. Do not decode, edit, or construct cursor values.</p>
        </Callout>
      </DocsSection>

      <Pager previous={{ href: "/docs/cli", title: "CLI reference" }} />
    </DocsShell>
  );
}
