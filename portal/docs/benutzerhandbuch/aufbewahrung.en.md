# History retention

The history service *ananas-chronik* keeps measurements (processor, network, drives, fill levels …), events (updates, backup runs) and values of other apps. This page sets for how long and how much.

## Limits

- **Keep at most (days):** default 365. One-minute values are kept for 31 days, older values as 15-minute averages, events up to the maximum age.
- **Use at most (GiB):** default 10. This means the database file including its write-ahead log. Above the limit the service deletes the oldest measurements first, then events, and frees the space.

Whatever is reached first counts. Lowering the limits deletes data for good; the portal asks first.

At the top: the **space used** as a bar, the **oldest value** and the number of stored measurements and events.

## Access for other apps

An app can store its own values and events in the history, for example a scale or a script. For that you create a **token** here and give it to the app.

- A token belongs to a name (lower-case letters, digits, `-` and `_`). With it the app may only write and read series and events that start with `app.<name>.`.
- The token is shown **only once**, right after creating it. Copy it at once. Only a hash is stored; a lost token can only be deleted and created again.
- The app sends it as `Authorization: Bearer <token>` to the service's address, by default `127.0.0.1:8790`.
- **Delete** blocks the token at once. Values already stored stay until they expire.

Only members of the administrator groups may change limits and tokens.
