import React, { useState, useEffect, useCallback } from 'react';
import { Link } from 'react-router-dom';
import { ShoppingCart, Filter, Crown, CheckCircle } from 'lucide-react';
import { useAuth } from '../hooks/useAuth';
import api from '../services/api';
import { getImageUrl } from '../utils/helpers';
import { normalizeArtworkCards } from '../utils/artworks';
import { getMatureContentPreference, setMatureContentPreference } from '../utils/matureContent';
import ArtworkLightbox from './ArtworkLightbox';
import MockCheckoutModal from './MockCheckoutModal';
import { isSameUser } from '../utils/userId';

const Marketplace = () => {
  const { currentUser } = useAuth();
  const [artworks, setArtworks] = useState([]);
  const [loading, setLoading] = useState(true);
  const [selectedArtwork, setSelectedArtwork] = useState(null);
  const [offerDraft, setOfferDraft] = useState(null);
  const [checkout, setCheckout] = useState(null);
  const [cartItems, setCartItems] = useState([]);
  const [ownedArtworkIds, setOwnedArtworkIds] = useState<Set<string>>(new Set());
  const [filters, setFilters] = useState({
    priceRange: 'all',
    license: 'all',
    sortBy: 'recent',
    tags: '',
    dateFrom: '',
    dateTo: '',
  });
  const [page, setPage] = useState(1);
  const [hasMore, setHasMore] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [bookmarkIds, setBookmarkIds] = useState<Set<string>>(new Set());
  const [lightboxArtwork, setLightboxArtwork] = useState(null);
  const [includeMature, setIncludeMature] = useState(getMatureContentPreference);
  const limit = 12;

  const loadOwnedArtworks = useCallback(async () => {
    if (!currentUser) {
      setOwnedArtworkIds(new Set());
      return;
    }
    try {
      const purchases = await api.getMyPurchases();
      const ids = new Set(
        (Array.isArray(purchases) ? purchases : []).map((p) =>
          String(p.artwork?.id || p.artworkId || '')
        ).filter(Boolean)
      );
      setOwnedArtworkIds(ids);
    } catch (error) {
      console.error('Error loading owned artworks:', error);
    }
  }, [currentUser]);

  useEffect(() => {
    loadOwnedArtworks();
  }, [loadOwnedArtworks]);

  useEffect(() => {
    if (currentUser) {
      api.getMyBookmarkIds().then((ids) => setBookmarkIds(new Set(ids.map(String)))).catch(() => {});
    }
  }, [currentUser]);

  useEffect(() => {
    setPage(1);
    loadMarketplaceArtworks(1, false);
  }, [filters, includeMature]);

  const priceParams = () => {
    switch (filters.priceRange) {
      case 'under-100':
        return { priceMax: 99.99 };
      case '100-500':
        return { priceMin: 100, priceMax: 500 };
      case 'over-500':
        return { priceMin: 500.01 };
      default:
        return {};
    }
  };

  const loadMarketplaceArtworks = async (pageNum = 1, append = false) => {
    try {
      if (append) setLoadingMore(true);
      else setLoading(true);
      const result = await api.getArtworks({
        forSale: true,
        license: filters.license !== 'all' ? filters.license : undefined,
        tags: filters.tags || undefined,
        dateFrom: filters.dateFrom || undefined,
        dateTo: filters.dateTo || undefined,
        page: pageNum,
        limit,
        includeMature,
        sort:
          filters.sortBy === 'price-low'
            ? 'price-asc'
            : filters.sortBy === 'price-high'
              ? 'price-desc'
              : filters.sortBy === 'popular'
                ? 'popular'
                : 'recent',
        ...priceParams(),
      });
      const normalized = normalizeArtworkCards(result.items).map((a) => ({
        ...a,
        marketplace: {
          ...a.marketplace,
          licensing: Array.isArray(a.marketplace?.licensing) ? a.marketplace.licensing : [],
          price: a.marketplace?.price || 0,
          sales: a.marketplace?.sales || 0,
        },
      }));
      setArtworks((prev) => (append ? [...prev, ...normalized] : normalized));
      setHasMore(result.hasMore);
      setPage(pageNum);
    } catch (error) {
      console.error('Error loading marketplace artworks:', error);
    } finally {
      setLoading(false);
      setLoadingMore(false);
    }
  };

  const addToCart = (artwork, license) => {
    if (isSameUser(artwork.userId, currentUser)) {
      alert('You cannot purchase your own artwork.');
      return;
    }
    const artworkAlreadyInCart = cartItems.some(
      (item) => String(item.artwork.id) === String(artwork.id)
    );
    if (!artworkAlreadyInCart && cartItems.length >= 50) {
      alert('Your cart can contain up to 50 artworks.');
      return;
    }
    setCartItems((previous) => {
      const existing = previous.find((item) => String(item.artwork.id) === String(artwork.id));
      if (existing) {
        return previous.map((item) =>
          String(item.artwork.id) === String(artwork.id) ? { ...item, license } : item
        );
      }
      return [...previous, { artwork, license }];
    });
    setSelectedArtwork(null);
  };

  const removeFromCart = (artworkId) => {
    setCartItems((previous) => previous.filter((item) => String(item.artwork.id) !== String(artworkId)));
  };

  const LicenseModal = ({ artwork, onClose, onMakeOffer }) => (
    <div className="fixed inset-0 z-50 overflow-y-auto">
      <div className="flex items-center justify-center min-h-screen pt-4 px-4 pb-20 text-center sm:block sm:p-0">
        <div className="fixed inset-0 bg-gray-500 bg-opacity-75 transition-opacity" onClick={onClose} />

        <div className="inline-block align-bottom bg-white dark:bg-gray-800 rounded-lg text-left overflow-hidden shadow-xl transform transition-all sm:my-8 sm:align-middle sm:max-w-lg sm:w-full">
          <div className="bg-white dark:bg-gray-800 px-4 pt-5 pb-4 sm:p-6 sm:pb-4">
            <h3 className="text-lg font-medium text-gray-900 dark:text-white mb-4">
              Choose license — {artwork.title || 'Artwork'}
            </h3>

            {artwork.files?.preview && (
              <img
                src={artwork.files.preview}
                alt={artwork.title || 'Artwork'}
                className="w-full h-48 object-cover rounded-lg mb-4"
              />
            )}

            <div className="space-y-3">
              {(artwork.marketplace?.licensing?.length
                ? artwork.marketplace.licensing
                : ['standard']
              ).map((license) => (
                <div
                  key={license}
                  className="flex items-center justify-between p-3 border border-gray-200 dark:border-gray-600 rounded-lg"
                >
                  <div>
                    <div className="font-medium text-gray-900 dark:text-white capitalize">
                      {license} License
                    </div>
                    <div className="text-sm text-gray-600 dark:text-gray-300">
                      {license === 'personal' && 'For personal use only'}
                      {license === 'commercial' && 'For commercial projects'}
                      {license === 'exclusive' && 'Exclusive rights'}
                      {license === 'standard' && 'Standard usage rights'}
                    </div>
                  </div>
                  <div className="flex flex-wrap justify-end gap-2">
                    <button
                      type="button"
                      onClick={() => onMakeOffer(artwork, license)}
                      className="rounded-lg border border-indigo-600 px-3 py-2 text-sm text-indigo-700 hover:bg-indigo-50 dark:text-indigo-300 dark:hover:bg-gray-700"
                    >
                      Make offer
                    </button>
                    <button
                      type="button"
                      onClick={() => addToCart(artwork, license)}
                      className="bg-indigo-600 text-white px-4 py-2 rounded-lg hover:bg-indigo-700"
                    >
                      Add to cart · ${artwork.marketplace?.price || 0}
                    </button>
                  </div>
                </div>
              ))}
            </div>
          </div>
        </div>
      </div>
    </div>
  );

  if (loading) {
    return (
      <div className="min-h-screen bg-gray-50 dark:bg-gray-900 py-8">
        <div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8">
          <div className="flex items-center justify-center h-64">
            <div className="animate-spin rounded-full h-12 w-12 border-b-2 border-indigo-600" />
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="min-h-screen bg-gray-50 dark:bg-gray-900 py-8">
      <div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8">
        <div className="mb-8">
          <h1 className="text-3xl font-bold text-gray-900 dark:text-white mb-4">Art Marketplace</h1>
          <p className="text-gray-600 dark:text-gray-300">
            Discover and purchase unique generative artworks
            <span className="ml-2 text-xs text-amber-600 dark:text-amber-400">
              · Mock checkout (dev — no real charges)
            </span>
          </p>
        </div>

        {cartItems.length > 0 && (
          <section className="bg-white dark:bg-gray-800 rounded-lg shadow-sm p-6 mb-8">
            <div className="flex flex-wrap items-center justify-between gap-3 mb-4">
              <h2 className="text-lg font-semibold text-gray-900 dark:text-white">
                Shopping cart ({cartItems.length})
              </h2>
              <button
                type="button"
                onClick={() => setCartItems([])}
                className="text-sm text-gray-600 dark:text-gray-300 hover:underline"
              >
                Clear cart
              </button>
            </div>
            <ul className="divide-y divide-gray-200 dark:divide-gray-700">
              {cartItems.map((item) => (
                <li
                  key={item.artwork.id}
                  className="flex items-center justify-between gap-4 py-3"
                >
                  <div className="min-w-0">
                    <p className="truncate font-medium text-gray-900 dark:text-white">
                      {item.artwork.title || 'Artwork'}
                    </p>
                    <p className="text-sm text-gray-500 dark:text-gray-400 capitalize">
                      {item.license} license
                    </p>
                  </div>
                  <div className="flex shrink-0 items-center gap-3">
                    <span className="font-semibold text-gray-900 dark:text-white">
                      ${Number(item.artwork.marketplace?.price || 0).toFixed(2)}
                    </span>
                    <button
                      type="button"
                      onClick={() => removeFromCart(item.artwork.id)}
                      className="text-sm text-red-600 dark:text-red-400 hover:underline"
                      aria-label={`Remove ${item.artwork.title || 'artwork'} from cart`}
                    >
                      Remove
                    </button>
                  </div>
                </li>
              ))}
            </ul>
            <div className="mt-4 flex flex-wrap items-center justify-between gap-3 border-t border-gray-200 dark:border-gray-700 pt-4">
              <p className="text-lg font-bold text-gray-900 dark:text-white">
                Estimated total: $
                {cartItems
                  .reduce((sum, item) => sum + Number(item.artwork.marketplace?.price || 0), 0)
                  .toFixed(2)}
              </p>
              <button
                type="button"
                onClick={() => setCheckout(cartItems)}
                className="rounded-lg bg-indigo-600 px-5 py-2 text-sm font-medium text-white hover:bg-indigo-700"
              >
                Checkout cart
              </button>
            </div>
          </section>
        )}

        <div className="bg-white dark:bg-gray-800 rounded-lg shadow-sm p-6 mb-8 overflow-hidden">
          <div className="flex items-center gap-2 mb-4">
            <Filter className="h-5 w-5 text-gray-400 shrink-0" />
            <span className="text-sm font-medium text-gray-700 dark:text-gray-300">Filters</span>
          </div>

          <label className="mb-4 flex items-start gap-3 rounded-lg border border-amber-300 bg-amber-50 p-3 text-amber-950 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-100">
            <input
              type="checkbox"
              checked={includeMature}
              onChange={(event) => {
                const enabled = event.target.checked;
                setIncludeMature(enabled);
                setMatureContentPreference(enabled);
              }}
              className="mt-1 rounded border-amber-500 text-indigo-600"
            />
            <span>
              <span className="block text-sm font-semibold">Show mature content (18+)</span>
              <span className="block text-sm">Only turn this on if you are an adult.</span>
            </span>
          </label>

          <div className="flex flex-wrap gap-3 items-end">
            <select
              value={filters.priceRange}
              onChange={(e) => setFilters((prev) => ({ ...prev, priceRange: e.target.value }))}
              className="min-w-[8.5rem] px-3 py-2 border border-gray-300 dark:border-gray-600 rounded-lg dark:bg-gray-700 dark:text-white text-sm"
            >
              <option value="all">All Prices</option>
              <option value="under-100">Under $100</option>
              <option value="100-500">$100 - $500</option>
              <option value="over-500">Over $500</option>
            </select>

            <select
              value={filters.license}
              onChange={(e) => setFilters((prev) => ({ ...prev, license: e.target.value }))}
              className="min-w-[8.5rem] px-3 py-2 border border-gray-300 dark:border-gray-600 rounded-lg dark:bg-gray-700 dark:text-white text-sm"
            >
              <option value="all">All Licenses</option>
              <option value="personal">Personal Only</option>
              <option value="commercial">Commercial Available</option>
              <option value="exclusive">Exclusive Rights</option>
            </select>

            <select
              value={filters.sortBy}
              onChange={(e) => setFilters((prev) => ({ ...prev, sortBy: e.target.value }))}
              className="min-w-[8.5rem] px-3 py-2 border border-gray-300 dark:border-gray-600 rounded-lg dark:bg-gray-700 dark:text-white text-sm"
            >
              <option value="recent">Most Recent</option>
              <option value="price-low">Price: Low to High</option>
              <option value="price-high">Price: High to Low</option>
              <option value="popular">Most Popular</option>
            </select>

            <input
              type="text"
              placeholder="Tags (comma-separated)"
              value={filters.tags}
              onChange={(e) => setFilters((prev) => ({ ...prev, tags: e.target.value }))}
              className="min-w-[12rem] flex-1 max-w-xs px-3 py-2 border border-gray-300 dark:border-gray-600 rounded-lg dark:bg-gray-700 dark:text-white text-sm"
            />

            <div className="flex flex-wrap gap-3 items-end">
              <label className="flex flex-col gap-1">
                <span className="text-xs text-gray-500 dark:text-gray-400">Posted from</span>
                <input
                  type="date"
                  value={filters.dateFrom}
                  onChange={(e) => setFilters((prev) => ({ ...prev, dateFrom: e.target.value }))}
                  className="w-[10.5rem] max-w-full px-3 py-2 border border-gray-300 dark:border-gray-600 rounded-lg dark:bg-gray-700 dark:text-white text-sm"
                />
              </label>
              <label className="flex flex-col gap-1">
                <span className="text-xs text-gray-500 dark:text-gray-400">Posted to</span>
                <input
                  type="date"
                  value={filters.dateTo}
                  onChange={(e) => setFilters((prev) => ({ ...prev, dateTo: e.target.value }))}
                  className="w-[10.5rem] max-w-full px-3 py-2 border border-gray-300 dark:border-gray-600 rounded-lg dark:bg-gray-700 dark:text-white text-sm"
                />
              </label>
            </div>
          </div>
        </div>

        <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 gap-6">
          {artworks.map((artwork) => (
            <div
              key={artwork.id}
              className="bg-white dark:bg-gray-800 rounded-xl shadow-md hover:shadow-xl transition-all duration-300 overflow-hidden group"
            >
              <div className="relative overflow-hidden">
                <img
                  src={artwork.files?.preview}
                  alt={artwork.title}
                  loading="lazy"
                  decoding="async"
                  className="w-full h-48 object-cover group-hover:scale-105 transition-transform duration-300 cursor-zoom-in"
                  onClick={() => setLightboxArtwork(artwork)}
                />
                <div className="absolute bottom-3 left-3 bg-black bg-opacity-50 text-white px-2 py-1 rounded text-sm">
                  ${artwork.marketplace?.price || 0}
                </div>
              </div>

              <div className="p-4">
                <h3 className="text-lg font-semibold text-gray-900 dark:text-white mb-2">
                  {artwork.title}
                </h3>
                <p className="text-gray-600 dark:text-gray-300 text-sm mb-3 line-clamp-2">
                  {artwork.description}
                </p>
                <div className="flex items-center justify-between pt-3 border-t border-gray-100 dark:border-gray-700">
                  <div className="text-sm text-gray-600 dark:text-gray-300">
                    {artwork.marketplace?.sales || 0} sales
                  </div>
                  {currentUser && isSameUser(artwork.userId, currentUser) ? (
                    <span className="text-xs text-gray-500 dark:text-gray-400 px-3 py-1 border border-gray-200 dark:border-gray-600 rounded-lg">
                      Your listing
                    </span>
                  ) : currentUser && ownedArtworkIds.has(String(artwork.id)) ? (
                    <Link
                      to="/licenses"
                      className="flex items-center space-x-1 text-green-700 dark:text-green-400 px-3 py-1 rounded-lg border border-green-200 dark:border-green-800 bg-green-50 dark:bg-green-900/20 text-sm font-medium"
                    >
                      <CheckCircle className="h-4 w-4" />
                      <span>Owned</span>
                    </Link>
                  ) : (
                  <button
                    type="button"
                    onClick={() => setSelectedArtwork(artwork)}
                    disabled={
                      !currentUser || isSameUser(artwork.userId, currentUser)
                    }
                    className="flex items-center space-x-1 bg-indigo-600 text-white px-3 py-1 rounded-lg hover:bg-indigo-700 disabled:bg-gray-400"
                  >
                      <ShoppingCart className="h-4 w-4" />
                      <span>Add to cart</span>
                    </button>
                  )}
                </div>
              </div>
            </div>
          ))}
        </div>

        {hasMore && (
          <div className="flex justify-center mt-8">
            <button
              type="button"
              onClick={() => loadMarketplaceArtworks(page + 1, true)}
              disabled={loadingMore}
              className="px-6 py-2 bg-indigo-600 text-white rounded-lg hover:bg-indigo-700 disabled:opacity-50"
            >
              {loadingMore ? 'Loading…' : 'Load more'}
            </button>
          </div>
        )}

        <ArtworkLightbox artwork={lightboxArtwork} onClose={() => setLightboxArtwork(null)} />

        {selectedArtwork && (
          <LicenseModal
            artwork={selectedArtwork}
            onClose={() => setSelectedArtwork(null)}
            onMakeOffer={(artwork, license) => {
              setSelectedArtwork(null);
              setOfferDraft({ artwork, license });
            }}
          />
        )}

        {offerDraft && (
          <OfferFormModal
            draft={offerDraft}
            onClose={() => setOfferDraft(null)}
            onSubmitted={() => window.alert('Offer submitted. You can track it from Offers.')}
          />
        )}

        {checkout && (
          <MockCheckoutModal
            items={checkout}
            onClose={() => setCheckout(null)}
            onSuccess={() => {
              setCartItems([]);
              alert('Cart purchase successful! View your licenses under My Licenses.');
              loadOwnedArtworks();
              loadMarketplaceArtworks(1, false);
            }}
            onPartial={(purchases) => {
              const completedIds = new Set(
                purchases.map((purchase) => String(purchase.artworkId || '')).filter(Boolean)
              );
              setCartItems((previous) =>
                previous.filter((item) => !completedIds.has(String(item.artwork.id)))
              );
              alert(
                `${completedIds.size} cart item(s) completed before checkout stopped. Remaining items are still in your cart.`
              );
              loadOwnedArtworks();
              loadMarketplaceArtworks(1, false);
            }}
          />
        )}
      </div>
    </div>
  );
};

const OfferFormModal = ({ draft, onClose, onSubmitted }) => {
  const [amount, setAmount] = useState('');
  const [message, setMessage] = useState('');
  const [error, setError] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const askingPrice = Number(draft.artwork.marketplace?.price || 0);

  useEffect(() => {
    setAmount(String(Math.max(0.01, Math.floor(askingPrice * 0.9 * 100) / 100)));
  }, [askingPrice]);

  const submitOffer = async (event) => {
    event.preventDefault();
    const offerAmount = Number(amount);
    if (!Number.isFinite(offerAmount) || offerAmount <= 0 || offerAmount >= askingPrice) {
      setError('Offer must be greater than zero and lower than the asking price.');
      return;
    }

    setSubmitting(true);
    setError('');
    try {
      await api.createArtworkOffer(draft.artwork.id, {
        amount: offerAmount,
        license: draft.license,
        message,
      });
      onSubmitted();
      onClose();
    } catch (requestError) {
      const requestErrorMessage = requestError?.response?.data?.error;
      setError(requestErrorMessage || 'Could not submit your offer. Please try again.');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="fixed inset-0 z-[55] overflow-y-auto">
      <div className="flex min-h-screen items-center justify-center p-4">
        <button
          type="button"
          className="fixed inset-0 bg-black/60"
          onClick={onClose}
          disabled={submitting}
          aria-label="Close offer form"
        />
        <form
          onSubmit={submitOffer}
          className="relative w-full max-w-md space-y-4 rounded-xl bg-white p-6 shadow-2xl dark:bg-gray-800"
          role="dialog"
          aria-modal="true"
          aria-labelledby="offer-form-title"
        >
          <h2 id="offer-form-title" className="text-xl font-semibold text-gray-900 dark:text-white">
            Make an offer
          </h2>
          <p className="text-sm text-gray-600 dark:text-gray-300">
            {draft.artwork.title || 'Artwork'} · {draft.license} license · Asking $
            {askingPrice.toFixed(2)}
          </p>
          <label className="block text-sm font-medium text-gray-700 dark:text-gray-200">
            Your offer
            <input
              type="number"
              min="0.01"
              max={askingPrice}
              step="0.01"
              required
              value={amount}
              onChange={(event) => setAmount(event.target.value)}
              className="mt-1 w-full rounded-lg border border-gray-300 px-3 py-2 dark:border-gray-600 dark:bg-gray-700 dark:text-white"
            />
          </label>
          <label className="block text-sm font-medium text-gray-700 dark:text-gray-200">
            Message (optional)
            <textarea
              maxLength={500}
              rows={3}
              value={message}
              onChange={(event) => setMessage(event.target.value)}
              className="mt-1 w-full rounded-lg border border-gray-300 px-3 py-2 dark:border-gray-600 dark:bg-gray-700 dark:text-white"
            />
          </label>
          {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
          <div className="flex justify-end gap-3">
            <button type="button" onClick={onClose} disabled={submitting} className="rounded-lg px-4 py-2 text-sm text-gray-600 dark:text-gray-300 disabled:opacity-50">
              Cancel
            </button>
            <button
              type="submit"
              disabled={submitting}
              className="rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white hover:bg-indigo-700 disabled:opacity-50"
            >
              {submitting ? 'Submitting…' : 'Submit offer'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
};

export default Marketplace;
