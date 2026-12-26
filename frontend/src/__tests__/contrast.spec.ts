import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import resolveConfig from 'tailwindcss/resolveConfig'
import { describe, expect, it } from 'vitest'
import tailwindConfig from '../../tailwind.config.js'
import { ACCENTS } from '@/utils/accent'
import {
  platformBadgeClass, platformBadgeLightClass, platformButtonClass, platformDiscountClass, platformTextClass,
} from '@/utils/platformColors'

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
const contrast = (a: Color, b: Color) => {
  const [dark, light] = [luminance(a), luminance(b)].sort((x, y) => x - y)
  return (light + 0.05) / (dark + 0.05)
}
const whiteOn = (color: Color) => contrast([255, 255, 255], color)
/** The sheen of the button: white, 12% at the top edge and none at the bottom, so 6% behind the text. */
const withSheen = (color: Color) => color.map((channel) => channel + (255 - channel) * 0.06) as Color

type Ramp = Record<string, string>
const theme = resolveConfig(tailwindConfig).theme as unknown as Record<'backgroundColor' | 'textColor', Record<string, Ramp | string>>

/** The color of a class such as `bg-teal-500/10` on a surface. */
function utility(name: string, vars: Record<string, string>, surface: Color): Color {
  const [, kind, hue, shade, alpha] = name.match(/^(bg|text)-([a-z]+)(?:-(\d+))?(?:\/(\d+))?$/)!
  const ramp = theme[kind === 'bg' ? 'backgroundColor' : 'textColor'][hue]
  const color = resolve(typeof ramp === 'string' ? (ramp === '#fff' ? '#ffffff' : ramp) : ramp[shade].replace(' / <alpha-value>', ''), vars)
  const opacity = alpha ? Number(alpha) / 100 : 1
  return color.map((channel, index) => channel * opacity + surface[index] * (1 - opacity)) as Color
}

/** Contrast between the text and the background that a class list sets, on a card. */
function contrastOf(classes: string, accent: string, dark: boolean): number {
  const vars = tokens(accent, dark)
  const card = resolve('var(--operator-card)', vars)
  const list = classes.split(' ')
  const find = (kind: string) => (dark && list.find((name) => name.startsWith(`dark:${kind}-`))?.slice(5)) || list.find((name) => name.startsWith(`${kind}-`))
  const background = find('bg') ? utility(find('bg')!, vars, card) : card
  return contrast(utility(find('text')!, vars, background), background)
}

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
    for (const shade of [500, 600, 700]) {
      expect(contrastOf(`bg-primary-${shade} text-white`, accent, dark), `bg-primary-${shade}`).toBeGreaterThanOrEqual(4.5)
    }
  })
})

describe('small colored text', () => {
  it.each([
    'bg-emerald-100 text-emerald-700', 'bg-green-100 text-green-700', 'bg-orange-100 text-orange-700', 'bg-amber-100 text-amber-700',
    'bg-red-100 text-red-700', 'bg-blue-100 text-blue-700',
  ])('meets WCAG AA on its tint in the light theme: %s', (classes) => {
    for (const accent of ACCENTS) expect(contrastOf(classes, accent, false), accent).toBeGreaterThanOrEqual(4.5)
  })

  it.each([
    'anthropic', 'openai', 'antigravity', 'gemini', 'grok', 'kimi', 'zhipu', 'deepseek', 'minimax', 'opencode_go', 'typesafe', 'composite', 'other',
  ])('meets WCAG AA for the provider %s in both themes', (platform) => {
    for (const [kind, classes] of Object.entries({
      badge: platformBadgeClass(platform), light: platformBadgeLightClass(platform), text: platformTextClass(platform),
      button: platformButtonClass(platform), discount: platformDiscountClass(platform),
    })) {
      for (const dark of [false, true]) expect(contrastOf(classes, 'iris', dark), `${kind}, ${dark ? 'dark' : 'light'}`).toBeGreaterThanOrEqual(4.5)
    }
  })
})
