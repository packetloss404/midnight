# Merge Policy

- The maintainer may merge straight to `main`. Peer review is not required;
  as of 2026-12-17 `main` has no required pull-request review.
- Pull requests remain welcome for outside contributions and for work the
  maintainer wants reviewed.
- Use the protected-branch baseline in `docs/governance/branch-protection.json`.
- Keep required status checks empty while GitHub Actions remain manual-only.
- Do not force-push protected branches.
- Release artifacts are built only from protected refs.
- Fork PR workflows must not access secrets or push images.
