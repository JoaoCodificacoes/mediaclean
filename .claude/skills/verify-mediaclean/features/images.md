# Image formats: JPEG (incl. MPO), PNG, GIF, WebP, BMP, PNM

Removed: Exif (except a non-normal orientation, rebuilt as the only tag), XMP, IPTC
and Photoshop blocks, MPF, FlashPix, JFXX thumbnails, COM comments, text chunks in
PNG (tEXt, zTXt, iTXt), GIF comments and XMP application blocks, WebP EXIF and XMP,
trailing bytes after the end of the picture.

Kept: picture data verbatim (JPEG scans, PNG IDAT and fdAT, GIF frames, WebP VP8/VP8L/
ALPH/ANIM frames), JFIF density, Adobe colour transform flag, the colour profile
(scrubbed: device manufacturer, model, attributes, creator, profile ID and date are
zeroed; manufacturer and copyright text tags are removed; colour transform tags kept).

Limits:
- MPO files keep only the first picture. The second is reported as a removed item.
- A colour profile split over several JPEG APP2 segments is dropped, and reported.
- PNM P1 (ASCII bitmap) is refused. P2 and P3 are re-emitted.
- BMP V5 profile is refused unless DropColorProfile is set.

Checks: `same` (Pillow, every frame), `recover`, `decodes`, `tags`. Mutations caught
by tests: XMP kept, PNG text kept, ICC manufacturer kept, ICC header not scrubbed.
