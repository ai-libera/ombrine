# Files, printing and PDF

This chapter covers downloads, saving pages, printing, making PDF files, and
reading and filling in PDF files in the built-in viewer.

## Read Markdown, text and patches

Open a local `.md` or `.markdown` file, follow a Markdown link, or open
a raw README served as plain text with one of those extensions. The
**Contents** links jump to the first 100 headings. Use **Raw** to check
the markup and **Rendered** to switch back. Find and print work on the
current view. Tab to a control and press Enter to activate it.

The preview supports a subset of Markdown including headings, emphasis,
lists, quotes, fenced code, simple pipe tables, task markers, strikethrough
and HTTP links. It treats HTML as text. Complex nesting, reference links
and footnotes may look different from a code hosting site.

Images appear as bracketed descriptions. **Load images** lets the page
request up to 64 images through the browser's usual filters. Remote
servers can then see those requests. Local images must be relative files
in the same directory. Links open as ordinary navigations.

Plain text and source files show line numbers. Use **Wrap lines** or
**Disable wrapping**, cycle **Tab width** between 4, 8 and 2 spaces, or
enter a number and activate **Go to line**. Numbers in the margin are
excluded from copied code. Highlighting is approximate and stops after
3,000 styled runs. Lines over 4,096 bytes stay plain. Patches show
additions, deletions and hunk headers. You cannot apply changes here.
HTML and XML files keep their normal browser views.

Previews stop at 128 KiB or 2,000 lines. Control characters such as
direction overrides appear as bracketed Unicode values. Use the original
file or download the link for a complete, unchanged copy.

## Read EPUB and FictionBook files

Open an unencrypted .epub or .fb2 file in Ombrine, follow a book link,
or open a finished book from Downloads. Links marked for download and
server attachments still save the file first.

- Select **☰** for the contents. Select a chapter to jump to it.
- Scroll normally, or use **‹** and **›**, Left and Right, Page Up and
  Page Down, or a horizontal swipe to move by a screen with some overlap.
  Home and End go to the start and end. The percentage tracks scrolling.
- **A−** and **A+** change size. **Aa** switches serif and sans serif,
  **↕** changes line spacing, **↔** changes line width, and **◐** cycles
  through light, sepia and dark. Size, font, width and theme are shared
  with reader view.
- Use Find in Page to search across chapters and Print to print the book.
  Ombrine remembers the last scroll offset when you leave a book, except
  in private windows. Changing the window size can shift that position.
  Clearing browsing history also clears positions saved in that period.

Books use a simplified layout. Ombrine keeps basic emphasis and alignment
and can display embedded PNG and JPEG illustrations. Scripts, forms,
remote images and embedded fonts are disabled. Web links leave the book.
Large files, encrypted books, fixed layouts and some older text encodings
may fail to open or display incorrectly.

## Download files

Click a download link as usual. Ombrine saves the file in your Downloads
folder, and a **Downloads** button appears in the toolbar, with a ring that
shows the progress.

Click the button to open the downloads bubble. It lists recent downloads
with buttons to **Pause**, **Resume**, **Cancel** or **Retry** them, and to
open a finished file or **Show in folder**. **Show all downloads** opens the
full list, about:downloads (Ctrl+J).

Other ways to download:

- right-click a link or an image and choose **Save link as…** or **Save
  image as…**;
- Alt+click a link (⌥-click on macOS).

### Choose where files go

In Settings › Downloads:

- **Location** is the folder for downloaded files. Leave it empty to use
  your Downloads folder.
- Turn on **Ask where to save each file before downloading** to choose a
  folder and a name each time.

Ombrine uses your system's save dialog. Where there is none, it shows its
own: type a full path, or pick a folder from the list.

### Background downloads and notifications

On Android, you can leave Ombrine while a file downloads. Android 13 and
later may ask for notification permission on the first download or site
notification. If you decline, you can still download with Ombrine open.
One progress notification shows the number of active transfers when there
are several. **Pause** and **Cancel** affect the displayed transfer. Open
Downloads to resume a paused file. Tap a completion to see the list, or
use **Retry** after a failure when available. If Android limits background
time, return to Ombrine to continue.

On iPhone and iPad, Ombrine asks before showing its first local alert.
A download has only a short time to finish after you switch apps. Return
to Ombrine to continue. Keep it open for large files. Site notifications
work while the page is running. Tap one to return to its tab.

On desktop, Ombrine can notify you of completion when all windows of
the profile are unfocused. Private downloads omit names from progress
notifications and produce no completion or failure alerts. The downloaded
file itself stays on your device.

If the system closes Ombrine, open **Downloads** and choose **Resume**
or **Retry**. Continuing from saved progress depends on the server
supporting byte ranges and the file still matching its saved version.
Other downloads may need to start again.

### Downloads that need a decision

Some downloads wait for you before they finish. The Downloads button shows a
warning badge, and the bubble offers **Keep** or **Discard**:

- **This type of file can harm your computer**: programs, scripts and other
  types that can run code.
- An insecure (`http:`) download started from a secure page.

Automatic downloads are off by default. A download you start yourself works
at once: a link or button you click (one download per click), an address
you type or a bookmark that turns out to be a file, and anything you save
from the browser (**Save page as…**, **Save image as…**, the context menu).
When a site starts a download on its own (a script, or a redirect or
refresh to a file, without a click), the downloads bubble asks whether
*site* may download files automatically: **Allow** or **Block**. A tab in
the background waits until you show it before it asks.

Ombrine remembers your answer for that site. Change it in **Settings › Site
settings › Automatic downloads** (**Ask**, **Allow** or **Block**, and
**Reset**): **Allow** lets the site download files without asking, and
**Block** refuses its downloads, even after a click. Private windows forget
their answers when they close. To restore the behavior of Chrome, which
lets each tab start one download without asking, turn on **Allow a site to
start one download on its own** in the same section; a site's own setting
still wins.

Ombrine never opens a downloaded file by itself. When you open one, it goes
to the program your system uses for that type. Programs (executables) are
never opened from the browser, and other risky types ask first (**Open
anyway?**). Downloaded files carry your system's "downloaded from the
internet" mark, so your OS can warn you too.

## Inspect data

Open a JSON file or navigate directly to a JSON response. **Tree** keeps
fields in source order and flags duplicate keys. Select a row to expand
or collapse it. Use Up and Down to move, Left and Right to close or open
a branch, and Home and End to jump. Enter a level and choose **Expand to
depth**, or enter text and press **Filter** to list matching keys and
values. Clear the filter and press Enter to restore the tree.

**Copy value** copies the selected JSON value including quotes and escapes.
**Copy path** gives a path such as `$.items[3].name`. Duplicate keys can
share a path. **Save** downloads the original bytes. **Headers** shows the
response headers. **Indented** starts automatically in text mode.

**Raw** shows the wrapped source in pages. Invalid input and XSSI prefixes
open here. Previews also switch to source above 4 MiB, at 64 nesting
levels, above 32,000 values or when a token exceeds 128 KiB. Long labels
end in an ellipsis. Use Raw or Save to inspect the full content.
If open previews reach the memory limit, new files open in Raw with
**Save** still available. The normal download and navigation size limits
still apply.

CSV and TSV open as a table. **Toggle header row** changes whether the
first record supplies headings. Select a cell, then sort its column as
text or numbers. Repeat to reverse the order. The − and + buttons change
column width. Arrows page across wide tables. Uneven rows show a warning.
Sorting leaves the source alone. Copying keeps leading zeros and formula
prefixes. A spreadsheet may interpret pasted text as a formula.

Plain XML also opens in the tree. Expand elements to see attributes,
namespace declarations, text, comments and CDATA. Indentation is for
reading. Use Save for the original whitespace and encoding. Documents
with a DTD fall back to source. XHTML, SVG, feeds and styled XML keep
their usual handling.

## Save a page

Press Ctrl+S or choose ☰ › **Save page as…**, then pick a format. In your
system's save dialog the formats are in the file type list; in Ombrine's own
dialog they're the row at the top.

| Format | What you get |
|---|---|
| **Webpage, complete** | An `.html` file plus a folder of its images, styles and other files. |
| **Single file (.mhtml)** | One `.mhtml` file with everything inside. Ombrine, Chrome and Edge can open it again. |
| **HTML only** | The page's original HTML, without images or styles. |
| **Text only** | The page's text in a `.txt` file. |

Ombrine remembers your last choice for the session. You can open a saved
`.mhtml` file in Ombrine like any page: its scripts don't run.

From the command line, `ombrine -save-page page.mhtml URL` does the same
without a window. See [Command line](command-line.md).

## Print a page

Press Ctrl+P or choose ☰ › **Print…**. The print preview opens next to the
page.

![The print preview](images/print.png)

| Setting | Choices |
|---|---|
| **Destination** | **Save as PDF**, or one of your printers |
| **Copies** | For a printer |
| **Pages** | **All**, **Odd pages only**, **Even pages only**, or **Custom** (for example `1-3, 5`) |
| **Layout** | **Portrait** or **Landscape** |
| **Color** | **Color** or **Black and white**, when the printer can do both |
| **Paper size** | The sizes your printer offers (Letter or A4 and others for PDF) |
| **Margins** | **Default**, **None**, **Minimum** or **Custom** |
| **Scale** | **Default** or **Custom** |
| **Options** | **Headers and footers** (date, title, address and page numbers), **Background graphics** |

For printers, **More settings** shows the rest of what the printer offers:
**Two-sided** printing and how to flip, pages per sheet, quality and paper
source. Click **Print** (or **Save**, for a PDF), or press Enter. Press Esc to
close the preview.

Ombrine finds printers in three places:

- the system's print server (CUPS on Linux and macOS);
- the Windows printers;
- printers on your local network that need no driver (IPP Everywhere,
  AirPrint or Mopria). Ombrine looks for these only while the preview is
  open, and only on your local network.

If it finds none, the preview offers **Save as PDF** only.

## Save a page as PDF

- In the print preview, choose **Save as PDF** as the destination, then
  **Save**.
- Or choose ☰ › **Save as PDF…** to skip the preview and use your last print
  settings.

The PDF keeps the page's text as real text, with the fonts embedded, so you
can select it, search it and copy it. Links still work, and the page's
headings become the PDF's bookmarks (its table of contents).

From the command line: `ombrine -print-to-pdf page.pdf URL`.

## Read PDF files

Ombrine opens PDF files in its own viewer, both links on the web and files
on your computer.

![The PDF viewer, with a form](images/pdf.png)

The toolbar at the top has:

- **☰** to show the sidebar, with page thumbnails and the document's
  outline when it has one. Drag the edge of the sidebar to resize it
  (double-click the edge to reset to the default width, or focus the
  divider and use the Left/Right arrow keys, Home/End, or Enter); Ombrine
  remembers the chosen width for your profile;
- the page number box: type a number to go to that page;
- zoom out, the zoom level and zoom in;
- fit to the window, and rotate;
- download (saves the PDF) and print.

You can select and copy the text, and Ctrl+F finds text in the whole
document. Links to web pages and to other pages of the document work.
If the PDF is protected with a password, the viewer asks for it.

The browser zoom controls zoom the PDF pages: Ctrl+plus, Ctrl+minus and
Ctrl+0, Ctrl with the mouse wheel, the zoom buttons in the menu, and
pinching on a touch screen. The viewer's toolbar and sidebar keep their
normal size, and the zoom is not remembered for the site.

The viewer never runs scripts in a PDF. It ignores every PDF action except
links and jumps to a page.

## Fill in PDF forms

When a PDF has a form, click a field and type, or tick the boxes and choose
from the lists. Tab moves to the next field.

To keep what you typed, click the viewer's download button, or press Ctrl+S.
The saved PDF holds your answers, and other PDF readers show them. Printing
prints them too.

Some limits:

- Scripts in forms don't run, so fields that calculate, format or check
  values do nothing. Buttons can still reset the form, open a web link, go
  to a page or print.
- Forms made only with XFA (an old Adobe format) can't be filled. The viewer
  shows a notice for those. Forms that also have a normal version are
  filled through it.
