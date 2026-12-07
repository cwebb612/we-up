import { createRouter, createWebHistory } from 'vue-router'

// Every route here must also work on a full page reload: the Go server
// returns index.html for any path without a file extension.
export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'dashboard', component: () => import('./pages/DashboardPage.vue') },
    { path: '/:pathMatch(.*)*', name: 'not-found', component: () => import('./pages/NotFoundPage.vue') },
  ],
})
