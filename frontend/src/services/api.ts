import axios from 'axios';
import { buildGetCacheKey, clearDedupCache, dedupedRequest } from './requestDedup';
import { normalizeArtworkList, type ArtworkListResult } from '../utils/artworks';
import { getMatureContentPreference } from '../utils/matureContent';

const client = axios.create({
  baseURL: '/api/v1',
  withCredentials: true
});

// attach auth header when we have token from cookie? cookie auto sent. Support WS token usage.
export const getAuthHeader = async () => {
  try {
    const res = await client.get('/auth/ping');
    return res.data?.token || '';
  } catch {
    return '';
  }
};

const api = {
  // Auth
  async register(data) {
    const res = await client.post('/auth/register', data);
    return res.data;
  },
  async login(data) {
    const res = await client.post('/auth/login', data);
    return res.data;
  },
  async logout() {
    const res = await client.post('/auth/logout');
    clearDedupCache();
    return res.data;
  },
  async forgotPassword(email) {
    const res = await client.post('/auth/forgot-password', { email });
    return res.data;
  },
  async resetPassword(token, password) {
    const res = await client.post('/auth/reset-password', { token, password });
    return res.data;
  },
  async getMe() {
    return dedupedRequest('users/me', async () => {
      const res = await client.get('/users/me');
      return res.data;
    });
  },

  // Artworks
  async getArtworks(params: Record<string, unknown> = {}): Promise<ArtworkListResult> {
    const requestParams = { ...params, includeMature: params.includeMature ?? getMatureContentPreference() };
    const key = buildGetCacheKey('artworks', requestParams);
    return dedupedRequest(key, async () => {
      const res = await client.get('/artworks', { params: requestParams });
      return normalizeArtworkList(res.data);
    });
  },
  async getTrendingArtworks(limit = 20, includeMature = getMatureContentPreference()) {
    const res = await client.get('/artworks/trending', { params: { limit, includeMature } });
    return res.data;
  },
  async getFeaturedArtworks(limit = 20, includeMature = getMatureContentPreference()) {
    const res = await client.get('/artworks/featured', { params: { limit, includeMature } });
    return res.data;
  },
  async searchArtworksByColor(params: {
    color: string;
    tolerance?: number;
    page?: number;
    limit?: number;
    includeMature?: boolean;
  }): Promise<ArtworkListResult> {
    const key = buildGetCacheKey('artworks/search/by-color', params);
    return dedupedRequest(key, async () => {
      const res = await client.get('/artworks/search/by-color', { params });
      return normalizeArtworkList(res.data);
    });
  },
  async getArtwork(id) {
    const includeMature = getMatureContentPreference();
    return dedupedRequest(`artworks/${id}:${includeMature}`, async () => {
      const res = await client.get(`/artworks/${id}`, { params: { includeMature } });
      return res.data;
    });
  },
  async getSimilarArtworks(id: string, limit = 8) {
    const res = await client.get(`/artworks/${id}/similar`, {
      params: { limit, includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async recordArtworkView(id) {
    const res = await client.post(`/artworks/${id}/view`);
    return res.data;
  },
  async createArtwork(payload) {
    const res = await client.post('/artworks', payload);
    return res.data;
  },
  async checkDuplicateArtwork(parameters: Record<string, unknown>) {
    const res = await client.post('/artworks/check-duplicate', { parameters });
    return res.data;
  },
  async updateArtwork(id, payload) {
    const res = await client.put(`/artworks/${id}`, payload);
    return res.data;
  },
  async getArtworkVersions(id: string) {
    const res = await client.get(`/artworks/${id}/versions`);
    return res.data;
  },
  async restoreArtworkVersion(id: string, versionId: string) {
    const res = await client.post(`/artworks/${id}/versions/${versionId}/restore`);
    return res.data;
  },
  async bulkManageArtworks(ids: string[], action: string, tag?: string) {
    const res = await client.post('/artworks/bulk', { ids, action, tag });
    return res.data;
  },
  async exportArtworks(ids: string[], watermark: { enabled: boolean; text: string; opacity: number; position: string }) {
    const res = await client.post('/artworks/export/batch', {
      ids,
      watermark: watermark.enabled,
      watermarkText: watermark.text,
      watermarkOpacity: watermark.opacity,
      watermarkPosition: watermark.position,
    }, { responseType: 'blob' });
    return res.data;
  },
  async likeArtwork(id) {
    const res = await client.post(`/artworks/${id}/like`);
    return res.data;
  },
  async unlikeArtwork(id) {
    const res = await client.delete(`/artworks/${id}/like`);
    return res.data;
  },
  async bookmarkArtwork(id) {
    const res = await client.post(`/artworks/${id}/bookmark`);
    return res.data;
  },
  async unbookmarkArtwork(id) {
    const res = await client.delete(`/artworks/${id}/bookmark`);
    return res.data;
  },
  async addComment(id, text, parentId = null) {
    const body: { text: string; parentId?: string } = { text };
    if (parentId) body.parentId = parentId;
    const res = await client.post(`/artworks/${id}/comments`, body);
    return res.data;
  },
  async getComments(id) {
    const includeMature = getMatureContentPreference();
    return dedupedRequest(`artworks/${id}/comments:${includeMature}`, async () => {
      const res = await client.get(`/artworks/${id}/comments`, {
        params: { includeMature },
      });
      return res.data;
    });
  },
  async updateComment(artworkId, commentId, text) {
    const res = await client.put(`/artworks/${artworkId}/comments/${commentId}`, { text });
    return res.data;
  },
  async deleteComment(artworkId, commentId) {
    const res = await client.delete(`/artworks/${artworkId}/comments/${commentId}`);
    return res.data;
  },
  async likeComment(artworkId, commentId) {
    const res = await client.post(`/artworks/${artworkId}/comments/${commentId}/like`);
    return res.data;
  },
  async unlikeComment(artworkId, commentId) {
    const res = await client.delete(`/artworks/${artworkId}/comments/${commentId}/like`);
    return res.data;
  },
  async getCheckoutQuote(id, license, offerId?: string) {
    const res = await client.get(`/artworks/${id}/checkout-quote`, {
      params: { license, offerId, includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async purchaseArtwork(id, license, idempotencyKey = null, offerId?: string) {
    const body: { license: string; idempotencyKey?: string; offerId?: string } = { license };
    if (idempotencyKey) body.idempotencyKey = idempotencyKey;
    if (offerId) body.offerId = offerId;
    const res = await client.post(`/artworks/${id}/purchase`, body, {
      params: { includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async createArtworkOffer(id: string, payload: { amount: number; license: string; message?: string }) {
    const res = await client.post(`/artworks/${id}/offers`, payload);
    return res.data;
  },
  async getMyOffers(direction: 'sent' | 'received') {
    const res = await client.get('/me/offers', { params: { direction } });
    return res.data;
  },
  async respondToOffer(id: string, payload: {
    action: 'accept' | 'reject' | 'counter' | 'accept_counter' | 'withdraw';
    counterAmount?: number;
    counterMessage?: string;
  }) {
    const res = await client.patch(`/offers/${id}`, payload);
    return res.data;
  },
  async purchaseArtworks(
    items: Array<{ artworkId: string; license: string }>,
    idempotencyKey: string
  ) {
    const res = await client.post('/purchases/batch', { items, idempotencyKey }, {
      params: { includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async getMyPurchases() {
    const res = await client.get('/me/purchases', {
      params: { includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async getMySales() {
    const res = await client.get('/me/sales');
    return res.data;
  },
  async getMyLicenses() {
    const res = await client.get('/me/licenses', {
      params: { includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async getArtworkOwnership(id) {
    const res = await client.get(`/artworks/${id}/ownership`);
    return res.data;
  },
  async downloadArtwork(id) {
    const res = await client.get(`/artworks/${id}/download`, {
      params: { includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async generatePreview(parameters) {
    const res = await client.post('/artworks/generate', parameters);
    return res.data;
  },
  async deletePreview(payload: { publicId?: string; url?: string }) {
    const res = await client.post('/artworks/preview/delete', payload);
    return res.data;
  },

  // Users
  async getProfile(username) {
    return dedupedRequest(`users/${username}`, async () => {
      const res = await client.get(`/users/${username}`);
      return res.data;
    });
  },
  async updateProfile(payload) {
    const res = await client.put('/users/me', payload);
    return res.data;
  },
  async requestVerification(statement: string) {
    const res = await client.post('/me/verification-request', { statement });
    return res.data;
  },
  async getAdminVerifications(status: string) {
    const res = await client.get('/admin/verifications', { params: { status } });
    return res.data;
  },
  async reviewAdminVerification(userId: string, payload: { status: 'approved' | 'rejected'; reviewNote: string }) {
    const res = await client.patch(`/admin/verifications/${userId}`, payload);
    return res.data;
  },
  async deleteAccount(password) {
    const res = await client.delete('/users/me', { data: { password } });
    return res.data;
  },
  async getUserLikedArtworks(username) {
    const res = await client.get(`/users/${username}/liked`, {
      params: { includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async getUserCollections(username) {
    const res = await client.get(`/users/${username}/collections`, {
      params: { includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async getUserArtworks(username) {
    const res = await client.get(`/users/${username}/artworks`, {
      params: { includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async searchUsers(q: string) {
    const res = await client.get('/users/search', { params: { q } });
    return res.data;
  },
  async follow(userId) {
    const res = await client.post(`/users/${userId}/follow`);
    return res.data;
  },
  async unfollow(userId) {
    const res = await client.delete(`/users/${userId}/follow`);
    return res.data;
  },
  async getNotifications() {
    return dedupedRequest('me/notifications', async () => {
      const res = await client.get('/me/notifications');
      return res.data;
    });
  },
  async markNotificationAsRead(id) {
    const res = await client.post(`/me/notifications/${id}/read`);
    return res.data;
  },
  async markAllNotificationsAsRead() {
    const res = await client.post('/me/notifications/read-all');
    return res.data;
  },
  async getDashboard() {
    const res = await client.get('/me/dashboard');
    return res.data;
  },
  async getMessageConversations() {
    const res = await client.get('/me/conversations');
    return res.data;
  },
  async createOrGetConversation(peerUserId: string) {
    const res = await client.post('/me/conversations', { peerUserId });
    return res.data;
  },
  async getConversationMessages(conversationId: string, params?: { beforeSeq?: number; limit?: number }) {
    const res = await client.get(`/me/conversations/${conversationId}/messages`, { params });
    return res.data;
  },
  async sendDirectMessage(conversationId: string, text: string, clientMessageId?: string) {
    const res = await client.post(`/me/conversations/${conversationId}/messages`, { text, clientMessageId });
    return res.data;
  },
  async markConversationRead(conversationId: string, lastReadSeq: number) {
    const res = await client.post(`/me/conversations/${conversationId}/read`, { lastReadSeq });
    return res.data;
  },
  async deleteConversation(conversationId: string) {
    const res = await client.delete(`/me/conversations/${conversationId}`);
    return res.data;
  },
  async getAnalytics() {
    const res = await client.get('/me/analytics');
    return res.data;
  },
  async exportAnalytics() {
    const res = await client.get('/me/analytics/export', { responseType: 'blob' });
    return res.data;
  },
  async getRecentlyViewed(limit = 12) {
    const res = await client.get('/me/recently-viewed', {
      params: { limit, includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async getTrendingTags(limit = 12) {
    const res = await client.get('/discovery/trending-tags', {
      params: { limit, includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async getPopularSearches(limit = 8) {
    const res = await client.get('/discovery/popular-searches', { params: { limit } });
    return res.data;
  },
  async getActivityFeed(limit = 30) {
    const res = await client.get('/discovery/activity', {
      params: { limit, includeMature: getMatureContentPreference() },
    });
    return res.data;
  },
  async recordSearch(payload: { query?: string; tags?: string; category?: string }) {
    const res = await client.post('/discovery/search-log', payload);
    return res.data;
  },
  async getSavedSearches() {
    const res = await client.get('/me/saved-searches');
    return res.data;
  },
  async createSavedSearch(name: string, filters: unknown) {
    const res = await client.post('/me/saved-searches', { name, filters });
    return res.data;
  },
  async deleteSavedSearch(id: string) {
    const res = await client.delete(`/me/saved-searches/${id}`);
    return res.data;
  },
  async getMyBookmarkIds() {
    const res = await client.get('/me/bookmarks');
    return res.data?.artworkIds || [];
  },
  async getNotificationPrefs() {
    const res = await client.get('/me/notification-prefs');
    return res.data;
  },
  async updateNotificationPrefs(prefs) {
    const res = await client.put('/me/notification-prefs', prefs);
    return res.data;
  },
  async getPresets() {
    const res = await client.get('/presets');
    return res.data;
  },
  async createPreset(payload) {
    const res = await client.post('/presets', payload);
    return res.data;
  },
  async updatePresetVisibility(id: string, isPublic: boolean) {
    const res = await client.patch(`/presets/${id}`, { isPublic });
    return res.data;
  },
  async deletePreset(id) {
    const res = await client.delete(`/presets/${id}`);
    return res.data;
  },
  async submitReport(payload) {
    const res = await client.post('/reports', payload);
    return res.data;
  },
  async getAdminReports(status: string) {
    const res = await client.get('/admin/reports', { params: { status } });
    return res.data;
  },
  async reviewAdminReport(id: string, payload: { status: string; action: string; reviewNote: string }) {
    const res = await client.patch(`/admin/reports/${id}`, payload);
    return res.data;
  },
  async healthCheck() {
    const res = await client.get('/health');
    return res.data;
  },

  // Sessions
  async getSessions() {
    const res = await client.get('/sessions');
    return res.data;
  },
  async joinSession(id) {
    const res = await client.post(`/sessions/${id}/join`);
    return res.data;
  },
  async leaveSession(id) {
    const res = await client.post(`/sessions/${id}/leave`);
    return res.data;
  },
  async createSession(payload) {
    const res = await client.post('/sessions', payload);
    return res.data;
  },
};

export default api;

