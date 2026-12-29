# outside-hello

An example abox extension from outside abox: a greeting in its configuration file,
`/etc/abox/ext/outside-hello/greeting.conf`, and a data folder, `/var/lib/outside-hello`. Version 2.0.0 drops 1.0.0's
service and adds the file.

```sh
abox ext validate .                                  # ok outside-hello 2.0.0 sha256:…
abox -b BOX ext update outside-hello --from .        # from a client: the diff, then the update
sudo abox ext update outside-hello --ref v2.0.0      # on the box, for an extension added from a git repository
```
