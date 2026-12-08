import { createRouter, createWebHistory } from 'vue-router'
import { setUnauthorizedHandler } from './api'
import { loadSession, session } from './auth'

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/setup', name: 'setup', component: () => import('./pages/LoginPage.vue'), meta: { public: true } },
    { path: '/login', name: 'login', component: () => import('./pages/LoginPage.vue'), meta: { public: true } },
    { path: '/', name: 'home', component: () => import('./pages/DashboardPage.vue') },
    { path: '/monitors/new', name: 'monitor-new', component: () => import('./pages/MonitorFormPage.vue') },
    {
      path: '/monitors/:id(\\d+)',
      name: 'monitor',
      component: () => import('./pages/MonitorPage.vue'),
      props: (route) => ({ id: Number(route.params.id) }),
    },
    {
      path: '/monitors/:id(\\d+)/edit',
      name: 'monitor-edit',
      component: () => import('./pages/MonitorFormPage.vue'),
      props: (route) => ({ id: Number(route.params.id) }),
    },
    { path: '/webhooks', name: 'webhooks', component: () => import('./pages/WebhooksPage.vue') },
    {
      path: '/webhooks/reference',
      name: 'webhook-reference',
      component: () => import('./pages/WebhookReferencePage.vue'),
    },
    { path: '/api-keys', name: 'api-keys', component: () => import('./pages/ApiKeysPage.vue') },
    { path: '/settings', redirect: '/webhooks' },
    { path: '/alerts', redirect: '/webhooks' },
    { path: '/:pathMatch(.*)*', name: 'not-found', component: () => import('./pages/NotFoundPage.vue') },
  ],
})

router.beforeEach(async (to) => {
  if (!session.loaded) {
    await loadSession()
    if (session.error) return true
  }
  if (session.setupRequired) {
    return to.name === 'setup' ? true : { name: 'setup' }
  }
  if (to.meta.public) {
    if (session.username) return { name: 'home' }
    return to.name === 'login' ? true : { name: 'login' }
  }
  if (!session.username) {
    return { name: 'login', query: { next: to.fullPath } }
  }
  return true
})

setUnauthorizedHandler(() => {
  session.username = ''
  void router.push({ name: 'login', query: { next: router.currentRoute.value.fullPath } })
})
