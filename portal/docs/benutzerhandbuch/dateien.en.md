# File manager

![File manager](../bilder/en/dark/files.webp)

The file manager shows your shares right in the portal: browse folders, view files, upload, download, copy, move, rename and delete. You see only what your own rights on the NAS allow. There is no second password. Administrators also see the mounted drives under **Places**.

## Viewing a file

1. Under **Files** open a share and move through the folders.
2. Double-click (or `Enter`) on a file opens the **viewer**.
3. In the viewer, the arrow keys `←` and `→` (on a phone: swipe) go to the previous and next file; `Home` and `End` jump to the first and last. For pictures, `Space` or `F` switches between *Fit to window* and *Show at original size*.
4. `Esc` closes the viewer.

The viewer shows pictures, video, audio, PDF and text (the first part of a large file; it is never executed). Anything else you get with **Download** or **Open in new tab**. In tile view the list shows thumbnails, also for large photos on machines with plenty of memory.

## Uploading, copying, moving

- **Upload:** Drag files or folders from your computer's file manager into the window (*Release to upload here*) or choose **Upload**. Progress is in the *Upload* tray; single transfers can be cancelled. If a file already exists, the portal asks: replace, keep both or skip.
- **Copy, cut, paste:** as in your computer's file explorer, also with `Ctrl` + `C`, `X`, `V`. **Move to …** and **Copy to …** open a destination picker.
- **Download:** files singly or several together *As ZIP*.
- **Search:** The box filters the current folder; **Search in subfolders** searches everything below (15 seconds at most).

## Deleting and getting back

**Delete** moves to the share's recycle bin (folder `#recycle`) if it has one. Move something out of it to get it back; inside the bin, **Delete permanently** deletes for good. Shares without a recycle bin delete at once and permanently, and the portal says so. **Older versions** shows earlier states, see [Time travel](snapshots.md).

## On your computer

On Windows the same folders are in Explorer at `\\nas1`, on macOS in Finder via *Go → Connect to Server* and `smb://nas1`.

## If something does not work

- **"No permission":** Your rights on the NAS do not cover this folder. Ask the administrator for rights under [Shares](freigaben.md).
- **No preview:** There is no viewer for this kind of file. Download it.
- **The search stops:** There are too many files or the 15 seconds are up. Search in a deeper folder or with a more exact name.
- **"Already exists" or "Busy right now":** Use another name or try again in a moment.
