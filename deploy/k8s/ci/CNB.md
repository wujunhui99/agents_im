# CNB checkout

CI now fetches source from the Tencent CNB mirror instead of codeload.github.com:

```text
https://cnb.cool/agents-im/agents_im
```

Why:

- server/pod codeload throughput measured ~20–35 KB/s;
- CNB clone from the same node/pod measured ~2s for a shallow clone.

Every `.woodpecker/*.yaml` checkout does:

```bash
git init "$CI_WORKSPACE"
git remote add origin https://cnb.cool/agents-im/agents_im
git fetch --depth=1 origin "$CI_COMMIT_SHA"
git checkout --detach FETCH_HEAD
```

The CNB repository must contain the commit before the GitHub webhook runs.
Push to both remotes:

```bash
git push origin main
git push https://cnb.cool/agents-im/agents_im HEAD:main
```

The repository is public; no token is stored in pipeline config. If it becomes
private, inject a CNB token via a Woodpecker secret.

Fallback: if CNB is unavailable, restore the previous codeload checkout from
git history; do not silently fall back at runtime.
