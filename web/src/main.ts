import { createApp } from 'vue'
import Center from './Center.vue'
import './center.css'

export function open(root: HTMLElement, props: InstanceType<typeof Center>['$props']) {
  const app = createApp(Center, { ...props })
  app.mount(root)
  return () => app.unmount()
}
