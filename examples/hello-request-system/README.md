# hello-request-system

A complete request system without an outside service. People ask for movies, and
someone buys the discs. A request is done when the movie turns up in the
library, and removed when it is deleted later.

It shows how a `request_system.v1` plugin

- declares a permission of its own, for dubbed versions;
- asks for a version in a form, and answers clients that cannot show one;
- writes records with a unique key, so two people cannot ask for the same disc;
- leaves approval, limits and who may do what to the host;
- follows the library, and tells a deleted movie from a file being replaced.

A plugin that orders from another service also saves each order before sending
it. See [Crash recovery](../../docs/request-system.md#crash-recovery).

Run its tests with `go test ./examples/hello-request-system`.
