// Shared looks of image thumbnails (composer strip AttachmentStrip.vue, sent messages MessageImages.vue).

/** The 复制图片 button on an image thumbnail (composer strip, sent messages): top-left, shown on hover or keyboard focus, always on touch screens. */
export const THUMB_COPY =
  "absolute left-0.5 top-0.5 flex size-5 items-center justify-center rounded-full bg-black/60 text-white opacity-0 transition-opacity group-hover:opacity-90 hover:!opacity-100 touch:opacity-90 focus-visible:opacity-100 disabled:cursor-wait";
/**
 * Inner outline drawn over an image thumbnail (needs a positioned box): a mostly white picture,
 * like a screenshot cropped to its blank middle, still shows where the thumbnail is.
 */
export const THUMB_FRAME =
  "after:pointer-events-none after:absolute after:inset-0 after:rounded-[inherit] after:shadow-[inset_0_0_0_1px_rgb(0_0_0/0.12)] after:content-['']";
