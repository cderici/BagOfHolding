// The full-screen photo viewer's swipe rule.

/** The distance in CSS pixels a swipe must exceed to change the photo. */
export const swipeThreshold = 50;

/**
 * Returns the photo to show after a horizontal swipe of dx pixels on
 * photo index of count: a swipe to the left (dx < -50) shows the next
 * photo, to the right the previous one; the first and the last photo stay.
 */
export function swipeTarget(index: number, count: number, dx: number): number {
  if (dx < -swipeThreshold && index < count - 1) return index + 1;
  if (dx > swipeThreshold && index > 0) return index - 1;
  return index;
}
