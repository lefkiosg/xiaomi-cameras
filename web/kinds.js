// What the cameras can recognise. The order fixes the colours.
export const KINDS = [['person', 'Person', 'People'], ['vehicle', 'Vehicle', 'Vehicles'], ['pet', 'Pet', 'Pets'], ['package', 'Package', 'Packages']]
export const kindName = k => KINDS.find(x => x[0] === k)?.[1] || k
