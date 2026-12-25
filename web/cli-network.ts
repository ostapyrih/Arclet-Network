import {apiOrigin} from './site-hosts'

// The CLI already uses the public Network; any other host has to be named.
const network=apiOrigin||location.origin
export const networkArg=/^https:\/\/(arcletos\.com|arclet\.ostapyrih\.com)$/.test(network)?'':' --network '+network
