// Spells the tagline out of the company's name: each letter drops out of the logo and
// lands under it, the six stand there as the name for a moment, then they move together
// to their places while each opens into its word (E → Empowering, L → Life, …).
//
// It animates the page's own text with transforms, so every frame is sharp and words
// never cross: a word opens exactly as fast as its letter travels, so the gap to the
// next one only shrinks to a space. Each word is split into its initial and the rest
// for the length of the animation and put back as it was.

export interface LetterBox {
  /** The letter's centre and height in the viewport, in CSS pixels. */
  centerX: number
  centerY: number
  height: number
}

// Milliseconds from the start.
export const timing = { drop: 620, stagger: 75, hold: 120, open: 820 } as const

/** When the letters start to open, for `count` words. */
export const openAt = (count: number) => timing.drop + timing.stagger * (count - 1) + timing.hold
/** How long the whole animation takes. */
export const length = (count: number) => openAt(count) + timing.open

const LAND = 'cubic-bezier(0.22, 1, 0.36, 1)'
const OPEN = 'cubic-bezier(0.65, 0, 0.2, 1)'
// Of a letter's font size, how tall its capitals are. Used to start each at the logo's size.
const CAP = 0.7

interface Split {
  word: HTMLElement
  text: string
  initial: HTMLElement
  rest: HTMLElement
}

function split(word: HTMLElement): Split {
  const text = (word.textContent ?? '').trim()
  const [first, ...others] = [...text]
  const initial = document.createElement('span')
  const rest = document.createElement('span')
  for (const part of [initial, rest]) part.style.display = 'inline-block'
  initial.textContent = first ?? ''
  rest.textContent = others.join('')
  word.replaceChildren(initial, rest)
  return { word, text, initial, rest }
}

/**
 * Plays the animation over `words`, one per letter of the logo. Resolves when the words
 * stand as the page wrote them. `signal` ends it early, in the same state.
 */
export async function expandAcronym(words: HTMLElement[], letters: LetterBox[], accent: string, signal: AbortSignal): Promise<void> {
  const parts = words.map(split)
  // Read every position before the first write.
  const places = parts.map(({ initial }, index) => {
    const box = initial.getBoundingClientRect()
    const letter = letters[index]
    const size = parseFloat(getComputedStyle(initial).fontSize) || 24
    return {
      under: letter.centerX - (box.left + box.width / 2),
      up: letter.centerY - (box.top + box.height / 2),
      scale: Math.max(1, letter.height / (size * CAP)),
    }
  })
  const settled = words.length ? getComputedStyle(words[0]).color : accent
  const start = openAt(words.length)
  const animations = parts.flatMap(({ word, initial, rest }, index) => {
    const { under, up, scale } = places[index]
    word.dataset.revealed = ''
    const delay = index * timing.stagger
    return [
      // Out of the logo, and down to the line under it.
      initial.animate(
        [
          { transform: `translateY(${up}px) scale(${scale})`, opacity: 0, color: accent },
          { opacity: 1, offset: 0.3 },
          { transform: 'none', opacity: 1, color: accent },
        ],
        { duration: timing.drop, delay, easing: LAND, fill: 'both' },
      ),
      initial.animate([{ color: accent }, { color: settled }], { duration: timing.open, delay: start, easing: 'ease-in', fill: 'forwards' }),
      // The letter and the letters it opens into travel as one.
      word.animate([{ transform: `translateX(${under}px)` }, { transform: 'none' }], {
        duration: timing.open,
        delay: start,
        easing: OPEN,
        fill: 'backwards',
      }),
      rest.animate(
        [
          { clipPath: 'inset(-20% 100% -20% 0)', opacity: 0 },
          { opacity: 1, offset: 0.35 },
          { clipPath: 'inset(-20% -5% -20% 0)', opacity: 1 },
        ],
        { duration: timing.open, delay: start, easing: OPEN, fill: 'backwards' },
      ),
    ]
  })
  const stop = () => animations.forEach((animation) => animation.cancel())
  signal.addEventListener('abort', stop, { once: true })
  if (signal.aborted) stop()
  await Promise.allSettled(animations.map((animation) => animation.finished))
  signal.removeEventListener('abort', stop)
  stop()
  for (const { word, text } of parts) word.textContent = text
}
