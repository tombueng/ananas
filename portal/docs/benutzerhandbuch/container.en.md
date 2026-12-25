# Containers

![Containers](../bilder/en/dark/containers.webp)

This page lists all Docker containers, grouped by **stack**. A stack is a folder with a `compose.yaml` (or `docker-compose.yml`) directly below `/volume1/docker` or `/opt` – what Dockge manages. Stopped stacks without running containers appear too. Containers outside a stack are listed under *Single containers*.

## Finding updates

Every few hours the NAS checks whether there are newer images for the running containers. A container with a newer image carries the label **Update**, the stack shows the count. **Check for updates** above the list asks right away. Apply an update with **Update** on the stack.

Locally built images (for example `paperless-brother-scan:local`) cannot be checked; they appear without a label.

## Operating stacks

Each stack can be folded with the arrow on the left.

In the header of every stack:

- **Start** – `docker compose up -d`
- **Restart** – `docker compose restart`
- **Stop** – `docker compose down` (containers are removed, data in volumes and folders stays)
- **Update** – pull new images and recreate the containers with them (`pull` + `up -d`)

The output appears live in a window; the action keeps running if you close it.

## State

- **running** (green), **stopped** (grey), **restarting** (yellow).
- **healthy / unhealthy / checking:** result of the health check, if the container has one. *Unhealthy* means the container runs but its self-test fails.
- Below: how long the container has been running or when it ended. *Exited (0)* is a normal end; other numbers point to an error.
- **Ports** show which NAS port reaches the service (`8777→8000/tcp`: NAS port 8777 leads to port 8000 in the container).

## Operating

- **Start** starts a stopped container.
- **Restart** and **Stop** ask first, because the service goes away briefly or for good.
- **Log** shows the last lines of output. Choose 100 to 1000 lines, refresh automatically every 5 seconds and copy the text.

The list refreshes every 10 seconds. The search field finds containers by name, image and stack.

## What you cannot do here

Create stacks and edit compose files in **Dockge** (button *Open in Dockge*). The portal deliberately deletes nothing.

## When Docker is not reachable

*Docker is not reachable* means the Docker service is not running or the portal's root helper is missing:

```
systemctl status docker
systemctl status nasportal-helper
```
