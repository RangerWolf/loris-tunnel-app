import assert from 'node:assert/strict'
import { test } from 'node:test'
import { highRiskCommandsIn, isHighRiskCommand, parseCommandLines, validateCategoryInput } from '../src/utils/policy-commands.js'

test('parseCommandLines trims lines, skips blanks, deduplicates and locates invalid lines', () => {
  const parsed = parseCommandLines('  curl  \n\nagentcore\ncurl\nflink -v\n  \nagentcore\n')
  assert.deepEqual(parsed.commands, ['curl', 'agentcore'])
  assert.deepEqual(parsed.errors, [{ line: 5, value: 'flink -v' }])
})

test('parseCommandLines accepts custom CLI names and rejects unsupported characters', () => {
  const parsed = parseCommandLines('agentcore\nmy_tool.v2+x-1\n9lives\n-bad\nhas space\na/b\n' + 'x'.repeat(129))
  assert.deepEqual(parsed.commands, ['agentcore', 'my_tool.v2+x-1', '9lives'])
  assert.deepEqual(parsed.errors.map(error => error.line), [4, 5, 6, 7])
})

test('validateCategoryInput enforces names, command limits and duplicate categories', () => {
  const categories = [{ key: 'id:a', name: '其他', commands: ['curl'] }]
  assert.deepEqual(validateCategoryInput({ name: ' 其他 ', text: 'curl', categories }).errors.map(error => error.type), ['duplicateName'])
  assert.deepEqual(validateCategoryInput({ name: '其他', text: 'curl', categories, editingKey: 'id:a' }).errors, [])
  assert.deepEqual(validateCategoryInput({ name: '', text: '  ', categories }).errors.map(error => error.type), ['nameRequired', 'empty'])
  assert.deepEqual(validateCategoryInput({ name: 'x'.repeat(51), text: 'curl', categories }).errors.map(error => error.type), ['nameTooLong'])
  const tooMany = Array.from({ length: 201 }, (_, index) => 'cmd' + index).join('\n')
  assert.deepEqual(validateCategoryInput({ name: 'big', text: tooMany, categories }).errors.map(error => error.type), ['tooMany'])
  const valid = validateCategoryInput({ name: ' 其他 ', text: '  curl \n\nagentcore\ncurl', categories: [] })
  assert.equal(valid.name, '其他')
  assert.deepEqual(valid.commands, ['curl', 'agentcore'])
  assert.deepEqual(valid.highRisk, ['curl'])
})

test('high-risk command detection mirrors the gateway list and prefixes', () => {
  assert.equal(isHighRiskCommand('bash'), true)
  assert.equal(isHighRiskCommand('python3.11'), true)
  assert.equal(isHighRiskCommand('curl'), true)
  assert.equal(isHighRiskCommand('flink'), false)
  assert.equal(isHighRiskCommand('agentcore'), false)
  assert.deepEqual(highRiskCommandsIn(['flink', 'curl', 'bash', 'curl']), ['curl', 'bash'])
})
