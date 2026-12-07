PR validation belongs to the current head commit. An older success does not
qualify a changed revision.

CI, Packaging and the two native Windows PR workflows supersede ordinary updates
within the same workflow and PR. Explicit reruns use independent run/attempt
groups, so investigating an older commit cannot cancel current validation.
Main pushes, releases and manual dispatches also retain independent groups.

This changes scheduling, while retaining every job, test, limit and cleanup
step. GitHub concurrency handles run arrivals rather than commit ancestry;
required checks must still belong to the head being merged. See
[GitHub's concurrency documentation](https://docs.github.com/en/actions/concepts/workflows-and-actions/concurrency).
