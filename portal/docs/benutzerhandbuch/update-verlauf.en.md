# Update history

![Update history](../bilder/en/dark/update-history.webp)

The update history shows what was installed on the NAS when and how old the version already was at that moment. It lists operating system packages and, if the app updater runs, apps.

## The list

| Column | Meaning |
|---|---|
| When | Time of the change. |
| What | Name, kind (package or app), whether it was updated, installed or removed, and whether something went wrong. *Failed, rolled back* means: the new app version did not work properly and the old one was restored. *Only reported* means: there was a new version but it was not installed. |
| Version | From which version to which. |
| Published | Date of the version: the entry in the package's changelog, for apps the creation date of the image. |
| Delay | Installed minus published. It shows how quickly updates arrive. |
| Automatic | Whether the update came by itself (unattended-upgrades, app updater) or by hand. |

## Evaluating it

- At the top: the **number of changes**, the **typical delay** (median) and the **longest delay**.
- Two charts show **changes per month** and the **typical delay per month**. Read the values with the mouse or the arrow keys.
- **Period, kind, installed** and the **name search** narrow the list. The numbers and charts follow the filter. At the end *Show more* adds rows.

The data comes from the history service *ananas-chronik*. At its first start it reads the existing apt logs, so the history reaches back further than its installation. Without the service there is no update history; the page says so.
