# Tau

Run `make test vet` before you commit. User docs: `README.md` and `docs/reference.md`.

- Keep credentials out of the agent's reach. A secret goes to a proxy server on stdin, never into the container's disk, an argument list or the agent's environment. Host environment variables are never passed into the container. Add a test in `internal/proxy` for each new path a secret takes.
- Text in `pi-config/` costs every agent context. Put a rule in an extension's tool description, block reason or test before you put it in a skill.
- When a change alters what a user sees, update `README.md` or `docs/reference.md` in the same commit.
