## Why and how

Some repositories need containers to build or test: `docker run`, `docker compose`, testcontainers. The agents get them from this extension. It is also the engine that Memory (the `hindsight` extension) runs on.

It sets up two separate parts:

- **The root engine**, for the box's own services.
- **Rootless Docker**, in the agents' own user manager, for the agents' containers. It has no access to the root engine.

If Docker CE is already on the box, abox reuses it. The distribution's `docker.io` package stops the install: remove it first. abox does not manage Docker Desktop or any other engine.

You rarely add this one yourself: adding `hindsight` adds it for you. To add it directly:

```sh
abox ext add docker
```

## Remove and purge

```sh
abox ext remove docker
abox ext purge docker
```

`remove` keeps `/var/lib/docker` and `/var/lib/containerd`. `purge` deletes them, but only when abox installed the engine.

Removing it is refused while another extension, such as Memory, still needs Docker. See [Add, remove and purge an extension](/docs/how-to/extensions/).
