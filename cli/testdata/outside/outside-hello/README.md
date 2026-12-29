# outside-hello

An example abox extension from outside abox: a data folder, `/var/lib/outside-hello`, and a service that waits (abox
writes its unit from `services`, its sandbox in the unit's own text).

```sh
abox ext validate .                                  # ok outside-hello 1.0.0 sha256:…
abox -b BOX ext add --from .                         # from a client: the consent screen, then the add
sudo abox ext add --from https://HOST/OWNER/REPO@v1.0.0   # on the box, from a public git repository
```
