import { describe, expect, it } from 'vitest'
import { extractApiErrorMessage } from '../apiError'

describe('extractApiErrorMessage', () => {
  it('shows the reason that the gateway gave', () => {
    const error = { status: 400, code: 400, message: 'the group is not active' }

    expect(extractApiErrorMessage(error, 'Failed to change the group')).toBe('the group is not active')
  })

  it('names the failed action when the gateway gave no reason', () => {
    const error = { status: 500, code: 500, message: 'internal error' }

    expect(extractApiErrorMessage(error, 'Failed to change the group')).toBe('Failed to change the group')
  })
})
