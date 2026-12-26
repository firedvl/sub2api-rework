import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import tailwindConfig from '../../tailwind.config.js'
import { ACCENTS } from '@/utils/accent'

const css = readFileSync(join(__dirname, '..', 'style.css'), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')

type Color = [number, number, number]

/** Declarations of all rules for this selector; later ones win. */
function rule(selector: string): Record<string, string> {
  return Object.fromEntries([...css.matchAll(/([^{};]+)\{([^{}]*)\}/g)]
    .filter(([, selectors]) => selectors.split(',').some((item) => item.trim() === selector))
    .flatMap(([, , body]) => [...body.matchAll(/([\w-]+):\s*([^;]+);/g)].map(([, name, value]) => [name, value.trim()])))
}

function tokens(accent: string, dark: boolean): Record<string, string> {
  return { ...rule(':root'), ...rule(`:root[data-accent="${accent}"]`), ...(dark ? rule('.dark') : {}) }
}

function resolve(value: string, vars: Record<string, string>): Color {
  while (value.includes('var(')) value = value.replace(/var\((--[\w-]+)\)/g, (_, name: string) => vars[name])
  if (value.startsWith('#')) return [1, 3, 5].map((start) => parseInt(value.slice(start, start + 2), 16)) as Color
  return value.match(/[\d.]+/g)!.slice(0, 3).map(Number) as Color
}

const luminance = (color: Color) => {
  const [r, g, b] = color.map((channel) => channel / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4))
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}
const whiteOn = (color: Color) => 1.05 / (luminance(color) + 0.05)
/** The sheen of the button: white, 12% at the top edge and none at the bottom, so 6% behind the text. */
const withSheen = (color: Color) => color.map((channel) => channel + (255 - channel) * 0.06) as Color

type Ramp = Record<string, string>
const theme = tailwindConfig.theme.extend as { colors: { primary: Ramp }; backgroundColor?: { primary: Ramp } }
const utilities = theme.backgroundColor?.primary ?? theme.colors.primary

describe.each(ACCENTS)('white text on filled controls (%s)', (accent) => {
  it.each([['light', false], ['dark', true]] as const)('meets WCAG AA in the %s theme', (_name, dark) => {
    const vars = tokens(accent, dark)
    const primary = rule('.btn-primary').background
    const hover = rule('.btn-primary:hover:not(:disabled)').background

    expect(whiteOn(withSheen(resolve(primary, vars)))).toBeGreaterThanOrEqual(4.5)
    expect(whiteOn(withSheen(resolve(hover, vars)))).toBeGreaterThanOrEqual(4.5)
    expect(whiteOn(resolve(rule('.btn-danger').background, vars))).toBeGreaterThanOrEqual(4.5)
    // Counters, avatars and check marks.
    expect(whiteOn(resolve('var(--operator-accent)', vars))).toBeGreaterThanOrEqual(4.5)
    for (const [shade, value] of Object.entries(utilities).filter(([name]) => ['500', '600', '700'].includes(name))) {
      expect(whiteOn(resolve(value.replace(' / <alpha-value>', ''), vars)), `bg-primary-${shade}`).toBeGreaterThanOrEqual(4.5)
    }
  })
})
