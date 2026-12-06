import React from 'react';
import { Nav } from './components/Nav';
import { Hero } from './components/Hero';
import { Sections } from './components/Sections';
import { Install } from './components/Install';
import { Footer } from './components/Footer';

export const App: React.FC = () => (
  <div className="min-h-screen">
    <Nav />
    <main>
      <Hero />
      <Sections />
      <Install />
    </main>
    <Footer />
  </div>
);

export default App;
