import { expect, it } from 'vitest';
import { Bone, Group } from 'three';
import { createRiggedPerson } from './toonflow/riggedPerson';
import { characterAnimationBinding, characterAnimationBoneNames, createCharacterAnimationClipFor } from './toonflow/characterAnimations';

it.each(['bone', 'group', 'second-rig'])('rejects ambiguous required animation names: %s without mutation', kind => {
  const root = new Group(); root.add(createRiggedPerson('#6688bb'));
  const name = characterAnimationBoneNames('cc0Walk')[0];
  if (kind === 'second-rig') root.add(createRiggedPerson('#bb8866'));
  else { const duplicate = kind === 'bone' ? new Bone() : new Group(); duplicate.name = name; root.add(duplicate); }
  const before: string[] = []; root.traverse(node => before.push(`${node.uuid}:${node.name}`));
  expect(characterAnimationBinding(root, 'cc0Walk')).toMatchObject({ bindable: false, ambiguous: expect.arrayContaining([name]) });
  expect(() => createCharacterAnimationClipFor(root, 'cc0Walk')).toThrow('歧义');
  const after: string[] = []; root.traverse(node => after.push(`${node.uuid}:${node.name}`));
  expect(after).toEqual(before); expect(root.animations).toEqual([]);
});

it('still accepts a single rig with unique required bones, but not a missing bone', () => {
  const root = createRiggedPerson('#6688bb');
  expect(characterAnimationBinding(root, 'cc0Walk')).toMatchObject({ bindable: true, missing: [], ambiguous: [] });
  const name = characterAnimationBoneNames('cc0Walk')[0];
  root.getObjectByName(name)!.name = 'deliberately-missing';
  expect(characterAnimationBinding(root, 'cc0Walk')).toMatchObject({ bindable: false, missing: expect.arrayContaining([name]), ambiguous: [] });
});
